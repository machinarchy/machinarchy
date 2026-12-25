package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const enforceInterval = 15 * time.Minute

// enforcing assigns a Configuration to every Host in enforce mode.
func enforcing(t *testing.T, f *managedFixture, items ...string) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	created, err := f.service.CreateConfiguration(ctx, f.operator, "enforced", fileDocument(items...), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(created.ID, 1, 10)
	spec.Mode = resource.ModeEnforce
	assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, "enforced", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

// enforceRound makes a check at at, answers its observations, then handles it
// as the Control Manager does. It ends the apply it requested, if any.
func enforceRound(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment, at time.Time, answer ...configv1.ItemResult) (*resource.EnforceResult, *resource.ConfigReconciliation) {
	t.Helper()
	ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{Source: "drift-enforce"})
	entry, err := f.service.CheckConfigAssignment(ctx, assignment, at)
	if err != nil || entry == nil {
		t.Fatalf("check = %+v, %v", entry, err)
	}
	plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
	if err != nil {
		t.Fatal(err)
	}
	done := map[resource.ID]bool{}
	for _, host := range plan.Hosts {
		if host.OperationID != "" && !done[host.OperationID] {
			done[host.OperationID] = true
			finishObserve(t, f, host.OperationID, answerWith(answer...))
		}
	}
	result, err := f.service.EnforceConfigCheck(ctx, *entry, enforceInterval, at)
	if err != nil {
		t.Fatal(err)
	}
	if result != nil && result.Outcome == resource.EnforceApplying {
		apply, err := f.service.GetConfigApply(ctx, f.owner, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		ended := map[resource.ID]bool{}
		for _, host := range apply.Hosts {
			if !ended[host.OperationID] {
				ended[host.OperationID] = true
				finishObserve(t, f, host.OperationID, answerWith())
			}
		}
	}
	return result, entry
}

func attemptsOf(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment) map[string]int {
	t.Helper()
	rows, err := f.stores.ResourceHosts.(resource.ConfigEnforcementRepository).ListConfigEnforcementAttempts(context.Background(), assignment.WorkspaceID, assignment.ID)
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, row := range rows {
		counts[string(row.HostID)+"/"+row.ItemID] = row.Attempts
	}
	return counts
}

func enforceStatus(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment) *resource.EnforcementStatus {
	t.Helper()
	got, err := f.service.GetConfigAssignment(context.Background(), f.operator, string(assignment.ID))
	if err != nil || got.Enforcement == nil {
		t.Fatalf("assignment = %+v, %v", got, err)
	}
	return got.Enforcement
}

// TestEnforceNeedsStandingApproval: under a policy that holds config.apply, an
// enforce assignment is saved but acts as detect until an owner other than its
// last editor approves it; the approval ends with any change (ADR-078 §3).
func TestEnforceNeedsStandingApproval(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		setDependency(t, s, "identities", f.stores.Access)
		approvalHosts(t, f, 2)
		setRunApproval(s, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		assignment := enforcing(t, f, "motd")
		now := time.Now().UTC().Truncate(time.Second)

		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementAwaitingApproval || status.Message == "" {
			t.Fatalf("status before approval = %+v", status)
		}
		if got, _ := enforceRound(t, f, assignment, now, drifted("motd")); got == nil || got.Outcome != resource.EnforceHeld {
			t.Fatalf("unapproved enforce = %+v", got)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 0 {
			t.Fatalf("an apply was requested: %+v", events)
		}

		// Only an owner, by session, and never the last editor.
		if _, err := s.ApproveConfigEnforcement(ctx, f.operator, "enforced", assignment.ResourceVersion); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("operator approving = %v", err)
		}
		if _, err := s.ApproveConfigEnforcement(ctx, tokenOf(f.owner), "enforced", assignment.ResourceVersion); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("owner token approving = %v", err)
		}
		if _, err := s.ApproveConfigEnforcement(ctx, f.owner, "enforced", assignment.ResourceVersion+1); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("stale version = %v", err)
		}
		other, err := s.CreateConfiguration(ctx, f.owner, "other", fileDocument("other"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		own, err := s.CreateConfigAssignment(ctx, f.owner, "owned", detect(other.ID, 1, 10), "")
		if err != nil {
			t.Fatal(err)
		}
		ownSpec := own.ConfigAssignmentSpec
		ownSpec.Mode = resource.ModeEnforce
		if own, err = s.UpdateConfigAssignment(ctx, f.owner, own.ID, own.ResourceVersion, ownSpec, ""); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApproveConfigEnforcement(ctx, f.owner, "owned", own.ResourceVersion); !errors.Is(err, resource.ErrEnforceSelfApproval) {
			t.Fatalf("last editor approving = %v", err)
		}
		if _, err := s.ApproveConfigEnforcement(ctx, f.owner, "enforced", assignment.ResourceVersion); err != nil {
			t.Fatalf("approve = %v", err)
		}
		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementActive || status.ApprovedBy != f.owner.UserID {
			t.Fatalf("status after approval = %+v", status)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentEnforcementApproved); len(events) != 1 {
			t.Fatalf("approval audit = %+v", events)
		}

		// Approved: applies without holding the Operations for approval, every re-apply audited.
		got, entry := enforceRound(t, f, assignment, now.Add(time.Hour), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying || got.Operations != 1 {
			t.Fatalf("approved enforce = %+v", got)
		}
		plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		apply, err := s.GetConfigApply(ctx, f.owner, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range apply.Hosts {
			op, err := f.stores.Operations.GetOperation(ctx, assignment.WorkspaceID, host.OperationID)
			if err != nil || op.Status.State == resource.OperationPendingApproval {
				t.Fatalf("apply operation = %+v, %v", op, err)
			}
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 1 {
			t.Fatalf("apply audit = %+v", events)
		}

		// A change ends the approval, and so does a revision the approval did not cover.
		current, err := s.GetConfigAssignment(ctx, f.operator, "enforced")
		if err != nil {
			t.Fatal(err)
		}
		spec := current.ConfigAssignmentSpec
		spec.MaxTargets = 9
		if current, err = s.UpdateConfigAssignment(ctx, f.operator, current.ID, current.ResourceVersion, spec, ""); err != nil {
			t.Fatal(err)
		}
		if status := enforceStatus(t, f, current); status.State != resource.EnforcementApprovalOutdated {
			t.Fatalf("status after a change = %+v", status)
		}
		if got, _ := enforceRound(t, f, current, now.Add(3*time.Hour), drifted("motd")); got == nil || got.Outcome != resource.EnforceHeld {
			t.Fatalf("enforce after a change = %+v", got)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 1 {
			t.Fatalf("an apply was requested after the change: %+v", events)
		}

		// An approver who is no longer an owner no longer counts.
		user, err := f.stores.Users.CreateUser(ctx, "second", "second@example.test", "hash")
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, user.WorkspaceID, user.ID, domain.RoleOwner, 0); err != nil {
			t.Fatal(err)
		}
		second := domain.Principal{UserID: user.ID, WorkspaceID: user.WorkspaceID, Role: domain.RoleOwner}
		if _, err := s.ApproveConfigEnforcement(ctx, second, "enforced", current.ResourceVersion); err != nil {
			t.Fatal(err)
		}
		if status := enforceStatus(t, f, current); status.State != resource.EnforcementActive {
			t.Fatalf("status after the second approval = %+v", status)
		}
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, user.WorkspaceID, user.ID, domain.RoleOperator, 0); err != nil {
			t.Fatal(err)
		}
		if status := enforceStatus(t, f, current); status.State != resource.EnforcementApprovalOutdated {
			t.Fatalf("status after the approver lost the role = %+v", status)
		}
		if got, _ := enforceRound(t, f, current, now.Add(5*time.Hour), drifted("motd")); got == nil || got.Outcome != resource.EnforceHeld {
			t.Fatalf("enforce after the approver lost the role = %+v", got)
		}
	})
}

// TestEnforceNeedsNoApprovalWhereNothingHoldsTheApply: an owner has nothing to
// approve where the policy lets config.apply run, and enforcement is active.
func TestEnforceNeedsNoApprovalWhereNothingHoldsTheApply(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementActive {
			t.Fatalf("status = %+v", status)
		}
		if _, err := f.service.ApproveConfigEnforcement(ctx, f.owner, "enforced", assignment.ResourceVersion); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("approving where none is needed = %v", err)
		}
		detecting, err := f.service.CreateConfigAssignment(ctx, f.operator, "detecting", detect(assignment.ConfigurationID, 1, 10), "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.ApproveConfigEnforcement(ctx, f.owner, "detecting", detecting.ResourceVersion); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("approving a detect assignment = %v", err)
		}
		if detecting.Enforcement != nil {
			t.Fatalf("a detect assignment has an enforcement state: %+v", detecting.Enforcement)
		}
	})
}

// TestEnforceProtectedEnvironmentBoundToHosts: in a protected environment the
// approval names the exact Hosts; one that newly matches is observed only.
func TestEnforceProtectedEnvironmentBoundToHosts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		setDependency(t, s, "identities", f.stores.Access)
		hosts := approvalHosts(t, f, 3)
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		confirmed := domain.WithConfirmedEnvironments(ctx, []string{"prod"})
		move := func(id resource.ID) {
			t.Helper()
			host, err := s.GetHost(ctx, f.owner, id)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.UpdateHostInEnvironment(confirmed, f.owner, id, host.Metadata.Revision, host.Metadata.Generation, prod.ID, host.Spec); err != nil {
				t.Fatal(err)
			}
		}
		move(hosts[0])

		created, err := s.CreateConfiguration(ctx, f.operator, "prod-motd", fileDocument("motd"), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		spec := detect(created.ID, 1, 10)
		spec.Mode, spec.ConfirmEnvironment = resource.ModeEnforce, []string{"prod"}
		assignment, err := s.CreateConfigAssignment(ctx, f.operator, "prod-motd", spec, "")
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Second)

		// The policy holds nothing, but a protected Host needs the approval anyway.
		if status := enforceStatus(t, f, assignment); status.State != resource.EnforcementAwaitingApproval {
			t.Fatalf("status = %+v", status)
		}
		if got, _ := enforceRound(t, f, assignment, now, drifted("motd")); got == nil || got.Outcome != resource.EnforceHeld {
			t.Fatalf("unapproved protected enforce = %+v", got)
		}
		approved, err := s.ApproveConfigEnforcement(ctx, f.owner, "prod-motd", assignment.ResourceVersion)
		if err != nil || approved.Enforcement == nil || approved.Enforcement.State != resource.EnforcementActive {
			t.Fatalf("approve = %+v, %v", approved, err)
		}
		stored, err := f.stores.ResourceHosts.(resource.ConfigStandingApprovalRepository).GetConfigStandingApproval(ctx, assignment.WorkspaceID, assignment.ID)
		if err != nil || len(stored.ProtectedHosts) != 1 || stored.ProtectedHosts[0] != hosts[0] {
			t.Fatalf("stored approval = %+v, %v", stored, err)
		}

		got, _ := enforceRound(t, f, assignment, now.Add(time.Hour), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying {
			t.Fatalf("approved protected enforce = %+v", got)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 3 {
			t.Fatalf("attempts after the approved round = %v", counts)
		}

		// A Host that newly matches in the protected environment is not enforced.
		move(hosts[1])
		got, _ = enforceRound(t, f, assignment, now.Add(3*time.Hour), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying || got.Message == "" {
			t.Fatalf("enforce with a new protected Host = %+v", got)
		}
		counts := attemptsOf(t, f, assignment)
		if counts[string(hosts[1])+"/motd"] != 1 || counts[string(hosts[0])+"/motd"] != 2 || counts[string(hosts[2])+"/motd"] != 2 {
			t.Fatalf("attempts = %v: the unapproved protected Host was counted or an approved one was not", counts)
		}
	})
}

func TestEnforceAppliesWithBackoffAndCap(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		setDependency(t, s, "identities", f.stores.Access)
		hosts := approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		start := time.Now().UTC().Truncate(time.Second)

		// Drift found: an apply of the drifted item is requested as the assignment's last editor.
		result, entry := enforceRound(t, f, assignment, start, drifted("motd"))
		if result == nil || result.Outcome != resource.EnforceApplying || result.Operations != 1 {
			t.Fatalf("first handling = %+v", result)
		}
		plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		apply, err := s.GetConfigApply(ctx, f.owner, plan.ID)
		if err != nil || len(apply.Hosts) != 2 {
			t.Fatalf("apply = %+v, %v", apply, err)
		}
		op, err := f.stores.Operations.GetOperation(ctx, assignment.WorkspaceID, apply.Hosts[0].OperationID)
		if err != nil || op.CreatedBy.UserID != f.operator.UserID || op.Status.State == resource.OperationPendingApproval {
			t.Fatalf("apply operation = %+v, %v", op, err)
		}
		input := applyInput(t, f, op.ID)
		if len(input.Items) != 1 || input.Items[0].ID != "motd" || input.Items[0].Fingerprint == "" {
			t.Fatalf("apply input = %+v", input)
		}
		events := auditActions(t, f, domain.AuditConfigAssignmentApplied)
		if len(events) != 1 || events[0].Source != "drift-enforce" {
			t.Fatalf("audit = %+v", events)
		}
		if got := attemptsOf(t, f, assignment); got[string(hosts[0])+"/motd"] != 1 || got[string(hosts[1])+"/motd"] != 1 {
			t.Fatalf("attempts = %v", got)
		}

		// A check handled once is never handled again.
		if again, err := s.EnforceConfigCheck(ctx, *entry, enforceInterval, start.Add(time.Second)); err != nil || again != nil {
			t.Fatalf("handled again = %+v, %v", again, err)
		}

		// Drift that returns waits out a backoff that doubles: one interval after
		// the first apply, two after the second, then no more.
		for _, step := range []struct {
			after time.Duration
			want  string
			count int
		}{
			{1 * enforceInterval, resource.EnforceApplying, 2},
			{2 * enforceInterval, resource.EnforceClean, 2}, // 1 interval after the second apply: still waiting
			{3 * enforceInterval, resource.EnforceApplying, 3},
			{9 * enforceInterval, resource.EnforceClean, 3}, // the cap is reached
		} {
			got, _ := enforceRound(t, f, assignment, start.Add(step.after), drifted("motd"))
			if got == nil || got.Outcome != step.want {
				t.Fatalf("at +%s: %+v, want %s", step.after, got, step.want)
			}
			if counts := attemptsOf(t, f, assignment); counts[string(hosts[0])+"/motd"] != step.count {
				t.Fatalf("at +%s attempts = %v, want %d", step.after, counts, step.count)
			}
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 3 {
			t.Fatalf("applies = %d, want 3 (cap)", len(events))
		}

		// The loop is reported, not just held: both Hosts' items are suspended with a reason (F3).
		drift, err := s.GetConfigAssignmentDrift(ctx, f.operator, string(assignment.ID))
		if err != nil || len(drift.Suspended) != 2 {
			t.Fatalf("suspended = %+v, %v", drift, err)
		}
		for _, item := range drift.Suspended {
			if item.ItemID != "motd" || item.Attempts != resource.MaxEnforceAttempts || item.Reason == "" || item.Since.IsZero() {
				t.Fatalf("suspended item = %+v", item)
			}
		}
		since := drift.Suspended[0].Since
		// A further drifted check keeps the first suspension time and applies nothing.
		if got, _ := enforceRound(t, f, assignment, start.Add(9*enforceInterval+time.Minute), drifted("motd")); got == nil || got.Outcome != resource.EnforceClean {
			t.Fatalf("suspended handling = %+v", got)
		}
		if again, _ := s.GetConfigAssignmentDrift(ctx, f.operator, string(assignment.ID)); len(again.Suspended) != 2 || !again.Suspended[0].Since.Equal(since) {
			t.Fatalf("suspension changed: %+v", again.Suspended)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 3 {
			t.Fatalf("applies while suspended = %d, want 3", len(events))
		}

		// An item that stays compliant for long enough is forgotten; one that does not is kept.
		if got, _ := enforceRound(t, f, assignment, start.Add(10*enforceInterval), compliant("motd")); got == nil || got.Outcome != resource.EnforceClean {
			t.Fatalf("compliant = %+v", got)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 2 {
			t.Fatalf("attempts forgotten too early: %v", counts)
		}
		if _, _ = enforceRound(t, f, assignment, start.Add(12*enforceInterval), compliant("motd")); len(attemptsOf(t, f, assignment)) != 0 {
			t.Fatalf("attempts not forgotten after a calm period: %v", attemptsOf(t, f, assignment))
		}
		if calm, err := s.GetConfigAssignmentDrift(ctx, f.operator, string(assignment.ID)); err != nil || len(calm.Suspended) != 0 {
			t.Fatalf("suspension kept after a calm period: %+v, %v", calm, err)
		}
	})
}

func TestEnforceFailsClosed(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		now := time.Now().UTC().Truncate(time.Second)

		// A policy that now asks approval turns enforcement into detection.
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		got, _ := enforceRound(t, f, assignment, now, drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceHeld || got.Message == "" {
			t.Fatalf("approval required = %+v", got)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 0 {
			t.Fatalf("an apply was requested: %+v", events)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 0 {
			t.Fatalf("held check counted attempts: %v", counts)
		}
		setRunApproval(f.service, domain.RunApprovalPolicy{})

		// An assignment that changed after the check is not enforced on stale results.
		entry, err := f.service.CheckConfigAssignment(ctx, assignment, now.Add(time.Hour))
		if err != nil || entry == nil {
			t.Fatal(err)
		}
		spec := assignment.ConfigAssignmentSpec
		spec.MaxTargets = 9
		if _, err := f.service.UpdateConfigAssignment(ctx, f.operator, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
			t.Fatal(err)
		}
		result, err := f.service.EnforceConfigCheck(ctx, *entry, enforceInterval, now.Add(time.Hour))
		if err != nil || result == nil || result.Outcome != resource.EnforceSkipped {
			t.Fatalf("changed assignment = %+v, %v", result, err)
		}

		// A plan that still runs is left for the next step.
		stalePlan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		finishObserve(t, f, stalePlan.Hosts[0].OperationID, answerWith(drifted("motd")))
		fresh, err := f.service.GetConfigAssignment(ctx, f.operator, string(assignment.ID))
		if err != nil {
			t.Fatal(err)
		}
		pending, err := f.service.CheckConfigAssignment(ctx, fresh, now.Add(3*time.Hour))
		if err != nil || pending == nil {
			t.Fatal(err)
		}
		if result, err := f.service.EnforceConfigCheck(ctx, *pending, enforceInterval, now.Add(3*time.Hour)); err != nil || result != nil {
			t.Fatalf("pending plan = %+v, %v", result, err)
		}
	})
}

// conflictOnApplying stands for another replica that handled the check between
// this one's read and its record: the record of an apply is a conflict.
type conflictOnApplying struct {
	resource.ConfigEnforcementRepository
}

func (c conflictOnApplying) RecordConfigEnforcement(ctx context.Context, record *resource.ConfigEnforcement, attempts []resource.ConfigEnforcementAttempt, cleared []resource.ConfigEnforcementKey) error {
	if record.Outcome == resource.EnforceApplying {
		return resource.ErrConflict
	}
	return c.ConfigEnforcementRepository.RecordConfigEnforcement(ctx, record, attempts, cleared)
}

func TestEnforceStopsWhenAnotherReplicaHandledTheCheck(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		setDependency(t, s, "identities", f.stores.Access)
		approvalHosts(t, f, 1)
		assignment := enforcing(t, f, "motd")
		setDependency(t, s, "enforcements", conflictOnApplying{f.stores.ResourceHosts.(resource.ConfigEnforcementRepository)})
		at := time.Now().UTC().Truncate(time.Second)
		auditCtx := domain.WithAuditActor(ctx, domain.AuditActor{Source: "drift-enforce"})
		entry, err := s.CheckConfigAssignment(auditCtx, assignment, at)
		if err != nil || entry == nil {
			t.Fatalf("check = %+v, %v", entry, err)
		}
		plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		for _, host := range plan.Hosts {
			finishObserve(t, f, host.OperationID, answerWith(drifted("motd")))
		}
		result, err := s.EnforceConfigCheck(auditCtx, *entry, enforceInterval, at)
		if err != nil || result != nil {
			t.Fatalf("handled elsewhere = %+v, %v; want nothing to do", result, err)
		}
		if _, err := s.GetConfigApply(ctx, f.owner, plan.ID); err == nil {
			t.Fatal("an apply was requested for a check another replica handled")
		}
	})
}
