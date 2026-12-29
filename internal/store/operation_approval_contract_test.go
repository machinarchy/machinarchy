package store_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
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
		op, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{target}, Task: resource.ExecTask([]string{"reboot"}, false, 30), Concurrency: 1}, now)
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
	if err = approvals.DecideOperationApproval(ctx, stale, expected, nil); !errors.Is(err, resource.ErrConflict) {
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
	if err = approvals.DecideOperationApproval(ctx, first, expected, nil); err != nil {
		t.Fatal(err)
	}
	if err = again.Reject(10, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, again, expected, nil); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("second decision = %v, want ErrConflict", err)
	}
	got, err := f.stores.Operations.GetOperation(ctx, workspaceID, second.ID)
	if err != nil || got.Status.State != resource.OperationQueued || got.Status.Approval.Decision != resource.ApprovalApproved || got.Status.Approval.DecidedByUserID != 9 {
		t.Fatalf("approved run = %+v, %v", got.Status, err)
	}
	if !queued()[second.ID] {
		t.Fatal("an approved run is not queued")
	}

	// A confirmation by the only owner is kept as one, with its reason.
	confirmed := pending(now.Add(time.Hour))
	expected = confirmed.Revision
	const note = "confirmed by the only owner, who also asked for it"
	owner := f.onlyOwner(t, workspaceID)
	if err = confirmed.Release(owner, now, note); err != nil {
		t.Fatal(err)
	}
	f.onlyOwnerIsCounted(t, workspaceID, owner, now, func() error { return approvals.DecideOperationApproval(ctx, confirmed, expected, nil) })
	if queued()[confirmed.ID] {
		t.Fatal("a refused confirmation queued the run")
	}
	if err = approvals.DecideOperationApproval(ctx, confirmed, expected, nil); err != nil {
		t.Fatal(err)
	}
	got, err = f.stores.Operations.GetOperation(ctx, workspaceID, confirmed.ID)
	if err != nil || got.Status.Approval.Decision != resource.ApprovalConfirmed || got.Status.Approval.Note != note || got.ApprovedBySecondPerson() || !queued()[confirmed.ID] {
		t.Fatalf("confirmed run = %+v, %v", got.Status, err)
	}

	// A preparation gives root on the host, so the store takes only the approval
	// of a second person, or the only owner's confirmation of few hosts.
	sudo, sudoRevision, err := resource.NewAccessProfile(workspaceID, "approval-sudo", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "admin", Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "sudo-secret", Version: 1}, Enabled: true}, 7, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.stores.ResourceProfiles.CreateAccessProfile(ctx, sudo, sudoRevision); err != nil {
		t.Fatal(err)
	}
	list, err := resource.NewPrepareList(resource.NewExecutorLook(false, false, ""), nil, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	list.Hosts, list.Login = []resource.ID{host.Metadata.ID}, resource.PrepareLogin{User: "deploy", Profile: profile.ID, Revision: 1}
	input, err := json.Marshal(resource.PrepareInput{Profile: sudo.ID, Look: sudo.ID, Lists: []resource.PrepareList{list}})
	if err != nil {
		t.Fatal(err)
	}
	prepareTarget := target
	prepareTarget.AccessProfileID, prepareTarget.AccessProfileRevision = sudo.ID, sudoRevision.Revision
	prepare, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: owner}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{prepareTarget}, Task: resource.TaskSpec{Name: resource.TaskExecutorPrepare, Input: input, TimeoutSeconds: 30}}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err = prepare.RequireApproval(now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.CreateOperation(ctx, prepare); err != nil {
		t.Fatal(err)
	}
	decide := func(change func(*resource.Operation)) error {
		op, err := f.stores.Operations.GetOperation(ctx, workspaceID, prepare.ID)
		if err != nil {
			t.Fatal(err)
		}
		revision := op.Revision
		change(op)
		return approvals.DecideOperationApproval(ctx, op, revision, nil)
	}
	release := func(by int, note string, extra int) func(*resource.Operation) {
		return func(op *resource.Operation) {
			if err := op.Release(by, now, note); err != nil {
				t.Fatal(err)
			}
			for range extra {
				id, err := resource.NewResourceID()
				if err != nil {
					t.Fatal(err)
				}
				more := op.Spec.Targets[0]
				more.HostID = id
				op.Spec.Targets = append(op.Spec.Targets, more)
				op.Status.Targets = append(op.Status.Targets, resource.OperationTarget{Spec: more, State: resource.TargetPending})
			}
		}
	}
	for name, change := range map[string]func(*resource.Operation){
		"approved by who asked": release(owner, "", 0),
		"too many hosts":        release(owner, note, resource.MaxPrepareHostsAlone),
	} {
		if err = decide(change); !errors.Is(err, resource.ErrConflict) || queued()[prepare.ID] {
			t.Fatalf("%s = %v, want ErrConflict", name, err)
		}
	}
	confirmation := func() error { return decide(release(owner, note, 0)) }
	f.onlyOwnerIsCounted(t, workspaceID, owner, now, confirmation)
	if err = confirmation(); err != nil || !queued()[prepare.ID] {
		t.Fatalf("confirmed preparation = %v", err)
	}

	// Rejection cancels the targets; expiry lists only runs still pending.
	third := pending(now.Add(time.Hour))
	rejected, _ := f.stores.Operations.GetOperation(ctx, workspaceID, third.ID)
	expected = rejected.Revision
	if err = rejected.Reject(9, now); err != nil {
		t.Fatal(err)
	}
	if err = approvals.DecideOperationApproval(ctx, rejected, expected, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ = f.stores.Operations.GetOperation(ctx, workspaceID, third.ID); got.Status.State != resource.OperationCancelled || got.Status.Targets[0].State != resource.TargetCancelled {
		t.Fatalf("rejected run = %+v", got.Status)
	}
	listed, err := f.stores.Operations.ListOperations(ctx, resource.OperationListFilter{WorkspaceID: workspaceID})
	if err != nil {
		t.Fatal(err)
	}
	decisions := map[resource.ID]string{}
	for _, summary := range listed {
		decisions[summary.ID] = summary.ApprovalDecision
	}
	if decisions[op.ID] != "" || decisions[second.ID] != resource.ApprovalApproved || decisions[third.ID] != resource.ApprovalRejected {
		t.Fatalf("listed decisions = %v", decisions)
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
	capability, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{target}, Task: resource.TaskSpec{Name: "service.control", TimeoutSeconds: 30}}, now)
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
	if err != nil || got.Status.State != resource.OperationPendingApproval || got.Status.Approval == nil || got.Spec.Task.Name != "service.control" {
		t.Fatalf("stored pending capability run = %+v, %v", got, err)
	}
	if queued()[capability.ID] {
		t.Fatal("a pending capability run is in the queue scan")
	}

	// An owned Operation keeps its owner, and finishing it names the owner.
	owned, err := resource.NewOperation(workspaceID, resource.ActorRef{UserID: 7}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{target}, Task: resource.ExecTask([]string{"true"}, false, 30), Concurrency: 1}, now)
	if err != nil {
		t.Fatal(err)
	}
	owned.OwnerKind, owned.OwnerID = "schedule", "owner-1"
	if err = f.stores.Operations.CreateOperation(ctx, owned); err != nil {
		t.Fatal(err)
	}
	loaded, err = f.stores.Operations.GetOperation(ctx, workspaceID, owned.ID)
	if err != nil || loaded.OwnerKind != "schedule" || loaded.OwnerID != "owner-1" {
		t.Fatalf("owner = %q %q, %v", loaded.OwnerKind, loaded.OwnerID, err)
	}
	if err = loaded.RequestCancel(now); err != nil {
		t.Fatal(err)
	}
	if err = f.stores.Operations.UpdateOperation(ctx, loaded, owned.Revision); err != nil {
		t.Fatal(err)
	}
	// A later write of a finished Operation is not a new final transition.
	rewritten := loaded.Revision
	loaded.Revision++
	if err = f.stores.Operations.UpdateOperation(ctx, loaded, rewritten); err != nil {
		t.Fatal(err)
	}

	// One OperationFinished event per final transition, and none for an
	// unfinished Operation or a lost decision.
	claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "finished", time.Now().UTC().Add(time.Hour), time.Minute, 256)
	if err != nil {
		t.Fatal(err)
	}
	events := map[resource.ID][]eventing.OperationFinish{}
	for _, delivery := range claimed {
		if delivery.Envelope.Type != eventing.OperationFinished {
			continue
		}
		if err = delivery.Envelope.Validate(); err != nil {
			t.Fatal(err)
		}
		var payload eventing.OperationFinish
		if err = json.Unmarshal(delivery.Envelope.Data, &payload); err != nil {
			t.Fatal(err)
		}
		events[delivery.Envelope.Subject.ID] = append(events[delivery.Envelope.Subject.ID], payload)
	}
	for _, id := range []resource.ID{op.ID, third.ID, overdue.ID, owned.ID} {
		if len(events[id]) != 1 || events[id][0].State != string(resource.OperationCancelled) {
			t.Fatalf("finished events of %s = %+v, want one Cancelled", id, events[id])
		}
	}
	if len(events) != 4 {
		t.Fatalf("finished events for %d Operations, want 4: %+v", len(events), events)
	}
	if got := events[owned.ID][0]; got.OwnerKind != "schedule" || got.OwnerID != "owner-1" {
		t.Fatalf("finished event owner = %+v", got)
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
