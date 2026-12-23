package service

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// approvalHosts creates n managed hosts under one profile.
func approvalHosts(t *testing.T, f *managedFixture, n int) []resource.ID {
	t.Helper()
	ctx := context.Background()
	f.execution.Store(&domain.ExecutionPolicy{Enabled: true, AllowAny: true})
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "deploy-key", Purpose: secrets.PurposeSSHCredential, Value: "key material"})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "web", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Authentication: resource.AuthenticationPrivateKey, Username: "deploy", Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}})
	if err != nil {
		t.Fatal(err)
	}
	var ids []resource.ID
	for i := range n {
		name := "web-" + string(rune('a'+i))
		if i >= 26 {
			name = fmt.Sprintf("web-%d", i)
		}
		host, err := f.service.CreateHost(ctx, f.owner, name, nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID,
			AccessTarget: resource.HostAccessTarget{Endpoint: "192.0.2.10:22", Trust: []string{"SHA256:test"}}})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, host.Metadata.ID)
	}
	return ids
}

func run(argv ...string) TaskRequest {
	return TaskRequest{Task: resource.ExecTask(argv, false, 30), Concurrency: 1}
}

func auditActions(t *testing.T, f *managedFixture, action string) []domain.AuditEvent {
	t.Helper()
	events, err := f.stores.Audit.ListAuditEvents(context.Background(), f.owner.WorkspaceID, domain.AuditFilter{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	return events
}

func queuedIDs(t *testing.T, f *managedFixture) map[resource.ID]bool {
	t.Helper()
	keys, err := f.stores.Operations.(resource.OperationQueueRepository).ListQueuedOperations(context.Background(), 100)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[resource.ID]bool{}
	for _, key := range keys {
		ids[key.ID] = true
	}
	return ids
}

func TestRunApprovalIsOffByDefaultAndFollowsThePolicy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 3)

	op, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil || op.Status.State != resource.OperationQueued || op.Status.Approval != nil {
		t.Fatalf("default policy: %v state %s approval %+v", err, op.Status.State, op.Status.Approval)
	}

	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 2, Programs: []string{"reboot"}, TTL: time.Hour})
	for name, tc := range map[string]struct {
		hosts []resource.ID
		argv  []string
		want  resource.OperationState
	}{
		"too many hosts": {hosts, []string{"uptime"}, resource.OperationPendingApproval},
		"few hosts":      {hosts[:2], []string{"uptime"}, resource.OperationQueued},
		"listed program": {hosts[:1], []string{"/usr/sbin/reboot"}, resource.OperationPendingApproval},
	} {
		op, err := f.service.SubmitOperation(ctx, f.operator, tc.hosts, run(tc.argv...))
		if err != nil || op.Status.State != tc.want {
			t.Fatalf("%s: state %s, %v; want %s", name, op.Status.State, err, tc.want)
		}
		if tc.want == resource.OperationPendingApproval && (op.Status.Approval == nil || !op.Status.Approval.ExpiresAt.After(time.Now())) {
			t.Fatalf("%s: approval record %+v", name, op.Status.Approval)
		}
	}
	if events := auditActions(t, f, domain.AuditOperationCreated); len(events) == 0 {
		t.Fatal("no creation audit events")
	}
}

func TestPendingRunNeverReachesTheQueueUntilApproved(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})

	op, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil || op.Status.State != resource.OperationPendingApproval {
		t.Fatalf("submit: %v %s", err, op.Status.State)
	}
	if queuedIDs(t, f)[op.ID] {
		t.Fatal("a run waiting for approval is visible to the worker queue")
	}
	// The host cannot be deleted from under a pending run.
	host, err := f.service.GetHost(ctx, f.owner, hosts[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.DeleteHost(ctx, f.owner, hosts[0], host.Metadata.Revision); err == nil {
		t.Fatal("a host with a pending run was deleted")
	}

	approved, err := f.service.ApproveOperation(ctx, f.owner, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status.State != resource.OperationQueued || approved.Status.Approval.Decision != resource.ApprovalApproved || approved.Status.Approval.DecidedByUserID != f.owner.UserID {
		t.Fatalf("approved run = %+v approval %+v", approved.Status.State, approved.Status.Approval)
	}
	if !queuedIDs(t, f)[op.ID] {
		t.Fatal("an approved run is not queued")
	}
	events := auditActions(t, f, domain.AuditOperationApproved)
	if len(events) != 1 || events[0].TargetID != string(op.ID) {
		t.Fatalf("approval audit events = %+v", events)
	}
	// Decided once.
	if _, err := f.service.ApproveOperation(ctx, f.owner, op.ID); !errors.Is(err, resource.ErrNotPendingApproval) {
		t.Fatalf("second approval = %v", err)
	}
	if _, err := f.service.RejectOperation(ctx, f.owner, op.ID); !errors.Is(err, resource.ErrNotPendingApproval) {
		t.Fatalf("reject after approval = %v", err)
	}
}

func TestApprovalIsRefusedForTheWrongPeople(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	byOperator, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	byOwner, err := f.service.SubmitOperation(ctx, f.owner, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	if byOwner.Status.State != resource.OperationPendingApproval {
		t.Fatalf("an owner's own run skipped approval: %s", byOwner.Status.State)
	}

	for name, call := range map[string]func() error{
		"operator approves": func() error { _, err := f.service.ApproveOperation(ctx, f.operator, byOperator.ID); return err },
		"reader approves":   func() error { _, err := f.service.ApproveOperation(ctx, f.reader, byOperator.ID); return err },
		"operator rejects":  func() error { _, err := f.service.RejectOperation(ctx, f.operator, byOperator.ID); return err },
		"no user": func() error {
			_, err := f.service.ApproveOperation(ctx, domain.Principal{WorkspaceID: f.owner.WorkspaceID, Role: domain.RoleOwner}, byOperator.ID)
			return err
		},
		"no workspace": func() error {
			_, err := f.service.ApproveOperation(ctx, domain.Principal{UserID: f.owner.UserID, Role: domain.RoleOwner}, byOperator.ID)
			return err
		},
	} {
		if err := call(); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("%s = %v, want permission denied", name, err)
		}
	}
	if _, err := f.service.ApproveOperation(ctx, f.owner, byOwner.ID); !errors.Is(err, resource.ErrSelfApproval) {
		t.Errorf("self-approval = %v, want ErrSelfApproval", err)
	}
	if _, err := f.service.RejectOperation(ctx, f.owner, byOwner.ID); !errors.Is(err, resource.ErrSelfApproval) {
		t.Errorf("self-rejection = %v, want ErrSelfApproval", err)
	}
	other := f.owner
	other.WorkspaceID += 1000
	if _, err := f.service.ApproveOperation(ctx, other, byOperator.ID); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Errorf("cross-workspace approval = %v, want not found", err)
	}
	unknown, _ := resource.NewResourceID()
	if _, err := f.service.ApproveOperation(ctx, f.owner, unknown); !errors.Is(err, resource.ErrOperationNotFound) {
		t.Errorf("unknown run = %v", err)
	}
	// None of the refusals changed anything.
	for _, id := range []resource.ID{byOperator.ID, byOwner.ID} {
		op, err := f.service.GetOperation(ctx, f.owner, id)
		if err != nil || op.Status.State != resource.OperationPendingApproval || queuedIDs(t, f)[id] {
			t.Fatalf("run %s changed by a refused decision: %v %s", id, err, op.Status.State)
		}
	}
	if len(auditActions(t, f, domain.AuditOperationApproved))+len(auditActions(t, f, domain.AuditOperationRejected)) != 0 {
		t.Fatal("refused decisions were audited as decisions")
	}
}

func TestRejectCancelsAPendingRunAndNothingRuns(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	op, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	rejected, err := f.service.RejectOperation(ctx, f.owner, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rejected.Status.State != resource.OperationCancelled || rejected.FinishedAt == nil || rejected.Status.Approval.Decision != resource.ApprovalRejected {
		t.Fatalf("rejected run = %s %+v", rejected.Status.State, rejected.Status.Approval)
	}
	for _, target := range rejected.Status.Targets {
		if target.State != resource.TargetCancelled {
			t.Fatalf("target %s after a rejection: %s", target.Spec.DisplayName, target.State)
		}
	}
	if queuedIDs(t, f)[op.ID] {
		t.Fatal("a rejected run is queued")
	}
	if events := auditActions(t, f, domain.AuditOperationRejected); len(events) != 1 {
		t.Fatalf("rejection audit events = %d", len(events))
	}
	// With the run cancelled, its hosts can be deleted again.
	host, err := f.service.GetHost(ctx, f.owner, hosts[1])
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.DeleteHost(ctx, f.owner, hosts[1], host.Metadata.Revision); err != nil {
		t.Fatalf("delete after rejection: %v", err)
	}
	// The initiator can also withdraw a run that waits.
	setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"uptime"}, TTL: time.Hour})
	other, err := f.service.SubmitOperation(ctx, f.operator, hosts[:1], run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	cancelled, err := f.service.CancelOperation(ctx, f.operator, other.ID)
	if err != nil || cancelled.Status.State != resource.OperationCancelled {
		t.Fatalf("cancel of a pending run = %v %s", err, cancelled.Status.State)
	}
	if _, err := f.service.ApproveOperation(ctx, f.owner, other.ID); !errors.Is(err, resource.ErrNotPendingApproval) {
		t.Fatalf("approval of a cancelled run = %v", err)
	}
}

func TestExpiredApprovalCancelsInsteadOfApproving(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	hosts := approvalHosts(t, f, 2)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: 30 * time.Millisecond})
	late, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	swept, err := f.service.SubmitOperation(ctx, f.operator, hosts, run("uptime"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)

	if _, err := f.service.ApproveOperation(ctx, f.owner, late.ID); !errors.Is(err, resource.ErrApprovalExpired) {
		t.Fatalf("late approval = %v, want ErrApprovalExpired", err)
	}
	got, err := f.service.GetOperation(ctx, f.owner, late.ID)
	if err != nil || got.Status.State != resource.OperationCancelled || got.Status.Approval.Decision != resource.ApprovalExpired {
		t.Fatalf("late run = %v %s %+v", err, got.Status.State, got.Status.Approval)
	}
	if queuedIDs(t, f)[late.ID] {
		t.Fatal("a late approval queued the run")
	}

	n, err := resource.ExpireApprovals(ctx, f.stores.Operations, time.Now().UTC(), 100)
	if err != nil || n != 1 {
		t.Fatalf("sweep = %d, %v; want exactly the one still pending", n, err)
	}
	got, err = f.service.GetOperation(ctx, f.owner, swept.ID)
	if err != nil || got.Status.State != resource.OperationCancelled || got.Status.Approval.DecidedByUserID != 0 {
		t.Fatalf("swept run = %v %s %+v", err, got.Status.State, got.Status.Approval)
	}
	if n, err = resource.ExpireApprovals(ctx, f.stores.Operations, time.Now().UTC(), 100); err != nil || n != 0 {
		t.Fatalf("second sweep = %d, %v", n, err)
	}
	if events := auditActions(t, f, domain.AuditOperationApprovalExpired); len(events) != 2 {
		t.Fatalf("expiry audit events = %d, want 2", len(events))
	}
}

func TestCapabilityRunsFollowTheApprovalPolicy(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	var hosts []resource.ID
	for _, name := range []string{"agent-a", "agent-b"} {
		host, err := f.service.CreateHost(ctx, f.owner, name, nil, resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: profile.ID})
		if err != nil {
			t.Fatal(err)
		}
		hosts = append(hosts, host.Metadata.ID)
	}
	submit := func(principal domain.Principal, name string) *resource.Operation {
		t.Helper()
		op, err := f.service.SubmitOperation(ctx, principal, hosts, TaskRequest{Task: resource.TaskSpec{Name: name}})
		if err != nil {
			t.Fatalf("submit %s: %v", name, err)
		}
		return op
	}

	if op := submit(f.operator, "service.control"); op.Status.State != resource.OperationQueued || op.Status.Approval != nil {
		t.Fatalf("policy unset: %s %+v", op.Status.State, op.Status.Approval)
	}

	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
	if op := submit(f.operator, "service.status"); op.Status.State != resource.OperationQueued {
		t.Fatalf("read-only capability: %s", op.Status.State)
	}
	held := submit(f.operator, "service.control")
	if held.Status.State != resource.OperationPendingApproval || queuedIDs(t, f)[held.ID] {
		t.Fatalf("service.control: %s, queued %v", held.Status.State, queuedIDs(t, f)[held.ID])
	}
	byOwner := submit(f.owner, "service.control")
	if _, err := f.service.ApproveOperation(ctx, f.owner, byOwner.ID); !errors.Is(err, resource.ErrSelfApproval) {
		t.Fatalf("self approval = %v", err)
	}
	if _, err := f.service.ApproveOperation(ctx, f.operator, byOwner.ID); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("approval without runs:approve = %v", err)
	}
	if queuedIDs(t, f)[byOwner.ID] {
		t.Fatal("a refused decision queued the run")
	}
	if _, err := f.service.ApproveOperation(ctx, f.owner, held.ID); err != nil || !queuedIDs(t, f)[held.ID] {
		t.Fatalf("approval = %v, queued %v", err, queuedIDs(t, f)[held.ID])
	}

	setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{"service.control"}, TTL: 30 * time.Millisecond})
	late := submit(f.operator, "service.control")
	time.Sleep(60 * time.Millisecond)
	if _, err := f.service.ApproveOperation(ctx, f.owner, late.ID); !errors.Is(err, resource.ErrApprovalExpired) || queuedIDs(t, f)[late.ID] {
		t.Fatalf("late approval = %v, queued %v", err, queuedIDs(t, f)[late.ID])
	}
}
