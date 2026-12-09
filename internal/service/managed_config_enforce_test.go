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
	created, err := f.service.CreateConfiguration(ctx, f.operator, "enforced", fileDocument(items...))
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

func TestEnforceModeNeedsAnApplyWithoutApproval(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 2)
		created, err := f.service.CreateConfiguration(ctx, f.operator, "gated", fileDocument("motd"))
		if err != nil {
			t.Fatal(err)
		}
		spec := detect(created.ID, 1, 10)
		spec.Mode = resource.ModeEnforce
		f.service.SetRunApprovalPolicy(domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		if _, err := f.service.CreateConfigAssignment(ctx, f.operator, "gated", spec, ""); !errors.Is(err, ErrEnforceNeedsApproval) {
			t.Fatalf("enforce where an apply needs approval = %v", err)
		}
		spec.Mode = resource.ModeDetect
		detecting, err := f.service.CreateConfigAssignment(ctx, f.operator, "gated", spec, "")
		if err != nil {
			t.Fatal(err)
		}
		spec.Mode = resource.ModeEnforce
		if _, err := f.service.UpdateConfigAssignment(ctx, f.operator, detecting.ID, 1, spec, ""); !errors.Is(err, ErrEnforceNeedsApproval) {
			t.Fatalf("switching to enforce = %v", err)
		}
		f.service.SetRunApprovalPolicy(domain.RunApprovalPolicy{})
		if updated, err := f.service.UpdateConfigAssignment(ctx, f.operator, detecting.ID, 1, spec, ""); err != nil || updated.Mode != resource.ModeEnforce {
			t.Fatalf("enforce = %+v, %v", updated, err)
		}
	})
}

func TestEnforceAppliesWithBackoffAndCap(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		s.UseScheduleIdentities(f.stores.Access)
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
	})
}

func TestEnforceFailsClosed(t *testing.T) {
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		f.service.UseScheduleIdentities(f.stores.Access)
		approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		now := time.Now().UTC().Truncate(time.Second)

		// A policy that now asks approval turns enforcement into detection.
		f.service.SetRunApprovalPolicy(domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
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
		f.service.SetRunApprovalPolicy(domain.RunApprovalPolicy{})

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
