package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A run can say why. The text follows the arguments: who may not see those
// does not see it, and the audit trail only says that there was one.
func TestRunReason(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	s := f.service
	ids := approvalHosts(t, f, 1)
	const reason = "disk filled up, ticket <script> 42"
	request := TaskRequest{Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1, Reason: "  " + reason + " "}

	created, err := s.SubmitOperation(ctx, f.operator, ids, request)
	if err != nil {
		t.Fatal(err)
	}
	if full, err := s.GetOperation(ctx, f.operator, created.ID); err != nil || full.Spec.Reason != reason {
		t.Fatalf("operator sees %q, %v", full.Spec.Reason, err)
	}
	if read, err := s.GetOperation(ctx, f.reader, created.ID); err != nil || read.Spec.Reason != "" {
		t.Fatalf("reader sees %q, %v", read.Spec.Reason, err)
	}

	events, err := f.stores.Audit.ListAuditEvents(ctx, f.operator.WorkspaceID, domain.AuditFilter{Action: domain.AuditOperationCreated})
	if err != nil || len(events) != 1 || events[0].Details["reason"] != "given" {
		t.Fatalf("audit = %+v, %v", events, err)
	}
	for _, value := range events[0].Details {
		if strings.Contains(value, "ticket") {
			t.Fatalf("the audit trail holds the text: %v", events[0].Details)
		}
	}

	for name, bad := range map[string]string{
		"too long": strings.Repeat("é", resource.MaxRunReason+1),
		"newline":  "one\ntwo", "escape": "a\x1b[31m", "line separator": "a\u2028b", "not UTF-8": "a\xff",
	} {
		request.Reason = bad
		if _, err := s.SubmitOperation(ctx, f.operator, ids, request); !errors.Is(err, resource.ErrInvalidResource) {
			t.Errorf("%s = %v", name, err)
		}
	}
	request.Reason = strings.Repeat("é", resource.MaxRunReason)
	if _, err := s.SubmitOperation(ctx, f.operator, ids, request); err != nil {
		t.Errorf("at the limit = %v", err)
	}

	// The same key with another reason is another request.
	submit := func(why string) error {
		request.Reason = why
		keyed := SubmitRequest{HostIDs: ids, TaskRequest: request}
		_, err := s.SubmitIdempotent(ctx, f.operator, "why-1", keyed, func(ctx context.Context) (*resource.Operation, error) {
			return s.SubmitOperation(ctx, f.operator, ids, keyed.TaskRequest)
		})
		return err
	}
	if err := submit("first"); err != nil {
		t.Fatal(err)
	}
	if err := submit("second"); !errors.Is(err, resource.ErrIdempotencyKeyReused) {
		t.Fatalf("another reason = %v", err)
	}
}
