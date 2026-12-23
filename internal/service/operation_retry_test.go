package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestRetryOf(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 3)
		echo := func(word string, detach bool, timeout int) TaskRequest {
			return TaskRequest{Task: resource.ExecTask([]string{"echo", word}, detach, timeout), Concurrency: 1}
		}
		first, err := s.SubmitOperation(ctx, f.operator, hosts[:2], echo("a", false, 30))
		if err != nil {
			t.Fatal(err)
		}
		retry := echo("a", false, 30)
		retry.RetryOf = first.ID
		refused := func(name string, p domain.Principal, ids []resource.ID, request TaskRequest, want error) {
			t.Helper()
			if _, err := s.SubmitOperation(ctx, p, ids, request); !errors.Is(err, want) {
				t.Errorf("%s = %v", name, err)
			}
		}
		refused("unfinished run", f.operator, hosts[1:2], retry, domain.ErrInvalidInput)
		finishOperation(t, f, first, hosts[1])

		unknown := echo("a", false, 30)
		if unknown.RetryOf, err = resource.NewResourceID(); err != nil {
			t.Fatal(err)
		}
		refused("unknown run", f.operator, hosts[1:2], unknown, domain.ErrInvalidInput)
		refused("reader", f.reader, hosts[1:2], retry, domain.ErrPermissionDenied)
		refused("succeeded host", f.operator, hosts[0:1], retry, domain.ErrInvalidInput)
		refused("new host", f.operator, hosts[2:3], retry, domain.ErrInvalidInput)
		other := echo("b", false, 30)
		other.RetryOf = first.ID
		refused("other program", f.operator, hosts[1:2], other, domain.ErrInvalidInput)

		elsewhere := &resource.Operation{WorkspaceID: f.owner.WorkspaceID + 1}
		if err := s.linkRetry(ctx, f.owner, elsewhere, first.ID); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("other workspace = %v", err)
		}

		// Another timeout and a detached session are the same work.
		changed := echo("a", true, 60)
		changed.RetryOf = first.ID
		second, err := s.SubmitOperation(ctx, f.operator, hosts[1:2], changed)
		if err != nil {
			t.Fatal(err)
		}
		stored, err := s.GetOperation(ctx, f.reader, second.ID)
		if err != nil || stored.Spec.RetryOf != first.ID {
			t.Fatalf("stored retry = %+v, %v", stored, err)
		}

		// The link is part of what an idempotency key stands for.
		submit := func(request TaskRequest) (*resource.Operation, error) {
			return s.SubmitIdempotent(ctx, f.operator, "retry-1", SubmitRequest{HostIDs: hosts[1:2], TaskRequest: request},
				func(ctx context.Context) (*resource.Operation, error) {
					return s.SubmitOperation(ctx, f.operator, hosts[1:2], request)
				})
		}
		keyed, err := submit(retry)
		if err != nil {
			t.Fatal(err)
		}
		if again, err := submit(retry); err != nil || again.ID != keyed.ID {
			t.Fatalf("repeat = %+v, %v", again, err)
		}
		if _, err := submit(echo("a", false, 30)); !errors.Is(err, resource.ErrIdempotencyKeyReused) {
			t.Fatalf("same key without the link = %v", err)
		}
	})
}
