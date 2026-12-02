package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testOperationApproval covers ADR-066 persistence: a pending run is stored
// with its approval record, is invisible to the queue scan, is decided once
// (compare-and-swap), and the decision and its audit event commit together.
func testOperationApproval(t *testing.T, f *fixture) {
	ctx := context.Background()
	workspaceID := f.newWorkspace(t, "approval-workspace")
	now := time.Now().UTC()
	profile, profileRevision, err := resource.NewAccessProfile(workspaceID, "approval-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "approval-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, profileRevision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(workspaceID, 0, "approval-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	target := resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
		DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: profileRevision.Revision}
	pending := func(expires time.Time) *resource.Operation {
		op, err := resource.NewRunOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{target}, Run: &resource.RunSpec{Argv: []string{"reboot"}, TimeoutSeconds: 30, Concurrency: 1}}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err = op.RequireApproval(expires); err != nil {
			t.Fatal(err)
		}
		if err = f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		return op
	}
	approvals, ok := f.stores.Operations.(resource.OperationApprovalRepository)
	if !ok {
		t.Fatal("operation store does not implement OperationApprovalRepository")
	}
	queued := func() map[resource.ID]bool {
		keys, err := f.stores.Operations.(resource.OperationQueueRepository).ListQueuedOperations(ctx, 100)
		if err != nil {
			t.Fatal(err)
		}
		ids := map[resource.ID]bool{}
		for _, key := range keys {
			ids[key.ID] = true
		}
		return ids
	}

	op := pending(now.Add(time.Hour))
	loaded, err := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err != nil || loaded.Status.State != resource.OperationPendingApproval || loaded.Status.Approval == nil || loaded.Status.Approval.Decision != "" ||
		!loaded.Status.Approval.ExpiresAt.Equal(op.Status.Approval.ExpiresAt) {
		t.Fatalf("stored pending run = %+v, %v", loaded.Status, err)
	}
	if queued()[op.ID] {
		t.Fatal("a pending run is in the queue scan")
	}

	// A stale decision loses: the run was cancelled first.
	stale, _ := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	cancelled, _ := f.stores.Operations.GetOperation(ctx, workspaceID, op.ID)
	if err = cancelled.RequestCancel(now); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, cancelled, stale.Revision); err != nil {
		t.Fatal(err)
	}
	expected := stale.Revision
	if err = stale.Approve(9, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, stale, expected); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("approval of a cancelled run = %v, want ErrConflict", err)
	}
	if queued()[op.ID] {
		t.Fatal("a cancelled run was queued by a stale approval")
	}

	// Approve once; a second decision from the same revision loses.
	second := pending(now.Add(time.Hour))
	first, _ := f.stores.Operations.GetOperation(ctx, workspaceID, second.ID)
	again, _ := f.stores.Operations.GetOperation(ctx, workspaceID, second.ID)
	expected = first.Revision
	if err = first.Approve(9, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, first, expected); err != nil {
		t.Fatal(err)
	}
	if err = again.Reject(10, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, again, expected); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("second decision = %v, want ErrConflict", err)
	}
	got, err := f.stores.Operations.GetOperation(ctx, workspaceID, second.ID)
	if err != nil || got.Status.State != resource.OperationQueued || got.Status.Approval.Decision != resource.ApprovalApproved || got.Status.Approval.DecidedByUserID != 9 {
		t.Fatalf("approved run = %+v, %v", got.Status, err)
	}
	if !queued()[second.ID] {
		t.Fatal("an approved run is not queued")
	}

	// Rejection cancels the targets; expiry lists only runs still pending.
	third := pending(now.Add(time.Hour))
	rejected, _ := f.stores.Operations.GetOperation(ctx, workspaceID, third.ID)
	expected = rejected.Revision
	if err = rejected.Reject(9, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, rejected, expected); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.stores.Operations.GetOperation(ctx, workspaceID, third.ID); got.Status.State != resource.OperationCancelled || got.Status.Targets[0].State != resource.TargetCancelled {
		t.Fatalf("rejected run = %+v", got.Status)
	}
	overdue := pending(now.Add(-time.Minute))
	notYet := pending(now.Add(time.Hour))
	keys, err := approvals.ListExpiredApprovals(ctx, now, 100)
	if err != nil {
		t.Fatal(err)
	}
	found := map[resource.ID]bool{}
	for _, key := range keys {
		found[key.ID] = true
	}
	if !found[overdue.ID] || found[notYet.ID] || found[op.ID] || found[second.ID] || found[third.ID] {
		t.Fatalf("expired approvals = %v; want only the overdue pending run", keys)
	}
	if n, err := resource.ExpireApprovals(ctx, f.stores.Operations, now, 100); err != nil || n < 1 {
		t.Fatalf("ExpireApprovals = %d, %v", n, err)
	}
	if got, _ = f.stores.Operations.GetOperation(ctx, workspaceID, overdue.ID); got.Status.State != resource.OperationCancelled || got.Status.Approval.Decision != resource.ApprovalExpired {
		t.Fatalf("expired run = %+v", got.Status)
	}

	// A held capability run is stored and hidden from the queue the same way.
	capability, err := resource.NewCapabilityOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{target}, Capability: &resource.CapabilitySpec{Name: "service.control", TimeoutSeconds: 30}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = capability.RequireApproval(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.CreateOperation(ctx, capability); err != nil {
		t.Fatal(err)
	}
	got, err = f.stores.Operations.GetOperation(ctx, workspaceID, capability.ID)
	if err != nil || got.Status.State != resource.OperationPendingApproval || got.Status.Approval == nil || got.Spec.Capability == nil {
		t.Fatalf("stored pending capability run = %+v, %v", got, err)
	}
	if queued()[capability.ID] {
		t.Fatal("a pending capability run is in the queue scan")
	}

	// Each decision left one audit event; the chain still verifies.
	for action, want := range map[string]int{domain.AuditOperationApproved: 1, domain.AuditOperationRejected: 1, domain.AuditOperationApprovalExpired: 1} {
		events, err := f.stores.Audit.ListAuditEvents(ctx, workspaceID, domain.AuditFilter{Action: action})
		if err != nil || len(events) != want {
			t.Fatalf("%s events = %d, %v; want %d", action, len(events), err, want)
		}
	}
	if v, err := f.stores.Audit.VerifyAuditChain(ctx, workspaceID); err != nil || !v.Valid {
		t.Fatalf("audit chain: %+v, %v", v, err)
	}
}
