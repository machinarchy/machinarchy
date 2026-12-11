package store_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-072 §1: one user's key names at most one Operation in a workspace, also
// when duplicates are written at once, and a losing write leaves no trace.
func testOperationIdempotencyKeys(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "idempotency")
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(workspaceID, "keys", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "keys-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(workspaceID, 0, "keys-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	operation := func(user int, key string) *resource.Operation {
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: user}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation, DisplayName: "keys-host",
				AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
			Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 1}, now)
		if err != nil {
			t.Fatal(err)
		}
		if key != "" {
			op.IdempotencyKey, op.RequestFingerprint = key, []byte("request of "+key)
		}
		return op
	}
	keys := f.stores.Operations.(resource.IdempotencyRepository)
	if _, _, err := keys.FindOperationByKey(ctx, workspaceID, 7, "deploy-1"); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("unused key = %v", err)
	}

	const writers = 6
	results := make([]error, writers)
	ops := make([]*resource.Operation, writers)
	var wg sync.WaitGroup
	for i := range writers {
		ops[i] = operation(7, "deploy-1")
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = f.stores.Operations.CreateOperation(ctx, ops[i])
		}()
	}
	wg.Wait()
	var winner resource.ID
	for i, err := range results {
		switch {
		case err == nil && winner == "":
			winner = ops[i].ID
		case err == nil:
			t.Fatal("two Operations took the same key")
		case !errors.Is(err, resource.ErrConflict):
			t.Fatalf("duplicate = %v, want a conflict", err)
		}
	}
	id, request, err := keys.FindOperationByKey(ctx, workspaceID, 7, "deploy-1")
	if err != nil || id != winner || string(request) != "request of deploy-1" {
		t.Fatalf("FindOperationByKey = %s, %q, %v; want %s", id, request, err, winner)
	}
	if loaded, err := f.stores.Operations.GetOperation(ctx, workspaceID, id); err != nil || loaded.IdempotencyKey != "deploy-1" {
		t.Fatalf("GetOperation = %+v, %v", loaded, err)
	}
	var created int
	for _, event := range auditEvents(t, f, workspaceID) {
		if event.Action == domain.AuditOperationCreated {
			created++
		}
	}
	var outbox int
	if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM outbox_events WHERE subject_kind = 'operation' AND workspace_id = ?`,
		`SELECT COUNT(*) FROM outbox_events WHERE subject_kind = 'operation' AND workspace_id = $1`), workspaceID).Scan(&outbox); err != nil {
		t.Fatal(err)
	}
	if created != 1 || outbox != 1 {
		t.Fatalf("audit events = %d, outbox rows = %d; want 1 and 1", created, outbox)
	}

	// Another user or workspace does not see the key; runs without one never collide.
	if _, _, err := keys.FindOperationByKey(ctx, workspaceID, 8, "deploy-1"); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("another user's key = %v", err)
	}
	if _, _, err := keys.FindOperationByKey(ctx, workspaceID+1, 7, "deploy-1"); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Fatalf("another workspace's key = %v", err)
	}
	for _, op := range []*resource.Operation{operation(8, "deploy-1"), operation(7, ""), operation(7, "")} {
		if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatalf("create: %v", err)
		}
	}
	testOperationAttempts(t, f, operation(7, ""))
}

// ADR-072 §3: attempts are stored per target, and only while the target and
// its Operation are Running.
func testOperationAttempts(t *testing.T, f *fixture, op *resource.Operation) {
	t.Helper()
	ctx := context.Background()
	op.Spec.Retry = &resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 1}
	if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
		t.Fatal(err)
	}
	attempts := f.stores.Operations.(resource.TargetAttemptRepository)
	host := op.Spec.Targets[0].HostID
	set := func(n int) error { return attempts.SetTargetAttempts(ctx, op.WorkspaceID, op.ID, host, n) }
	if err := set(1); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("attempt on a queued Operation = %v", err)
	}
	revision := op.Revision
	if err := op.Start(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, op, revision); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
		WorkspaceID: op.WorkspaceID,
		OperationID: op.ID,
		HostID:      host,
		State:       resource.TargetRunning,
	}); err != nil {
		t.Fatal(err)
	}
	if err := set(2); err != nil {
		t.Fatal(err)
	}
	if err := set(resource.MaxRetryAttempts + 1); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("unbounded attempts = %v", err)
	}
	loaded, err := f.stores.Operations.GetOperation(ctx, op.WorkspaceID, op.ID)
	if err != nil || loaded.Status.Targets[0].Attempts != 2 || loaded.Spec.Retry == nil || *loaded.Spec.Retry != *op.Spec.Retry {
		t.Fatalf("loaded = %+v, %v", loaded, err)
	}
	revision = loaded.Revision
	if err := loaded.RequestCancel(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Operations.UpdateOperation(ctx, loaded, revision); err != nil {
		t.Fatal(err)
	}
	if err := set(3); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("attempt after a cancel request = %v", err)
	}
}
