package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func forbidding(mode, path string) []byte {
	return []byte("mode: " + mode + "\nrules:\n  - {id: etc, check: forbidden_path, paths: [" + path + "]}\n")
}

func policyDecisions(t *testing.T, f *managedFixture, assignment resource.ID) []resource.ConfigPolicyDecision {
	t.Helper()
	found, err := f.service.policyGate.configPolicies.ListConfigPolicyDecisions(context.Background(), f.owner.WorkspaceID, assignment, 0)
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// unreadablePolicies fails every read of the Config Policies.
type unreadablePolicies struct {
	resource.ConfigPolicyRepository
	err error
}

func (u unreadablePolicies) ListConfigPolicies(context.Context, domain.WorkspaceID, resource.ID, int) ([]resource.ConfigPolicy, error) {
	return nil, u.err
}

func TestConfigPolicyBlocksApply(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
		refused := func(what string, want error) {
			t.Helper()
			if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, want) {
				t.Fatalf("%s: apply = %v, want %v", what, err, want)
			}
			if _, err := s.GetConfigApply(ctx, f.operator, plan.ID); !errors.Is(err, resource.ErrConfigApplyNotFound) {
				t.Fatalf("%s: something was created: %v", what, err)
			}
		}

		// Published after the plan, and still decides.
		policy, err := s.CreateConfigPolicy(ctx, f.owner, "no-etc", forbidding("enforce", "/etc"))
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if err == nil || !strings.Contains(err.Error(), `2 of 2 hosts: policy "no-etc" revision 1 rule "etc"`) {
			t.Fatalf("refusal = %v", err)
		}
		refused("enforcing", resource.ErrConfigPolicyBlocked)
		// Both refusals were identical: one decision, one audit event.
		decisions := policyDecisions(t, f, assignment.ID)
		if len(decisions) != 1 || decisions[0].Outcome != resource.ConfigPolicyBlocked || decisions[0].Path != resource.ConfigPolicyPathApply ||
			decisions[0].PlanID != plan.ID || decisions[0].Actor.UserID != f.operator.UserID || decisions[0].BlockedHosts() != 2 ||
			decisions[0].Hosts[0].EnvironmentID == 0 || len(decisions[0].Violations) != 1 || decisions[0].Violations[0].ItemID != "motd" {
			t.Fatalf("decisions = %+v", decisions)
		}
		if events := auditActions(t, f, domain.AuditConfigPolicyBlocked); len(events) != 1 || events[0].TargetID != string(assignment.ID) {
			t.Fatalf("audit = %+v", events)
		}

		// One blocked Host refuses the whole apply.
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 1,
			append([]byte("scope: {hosts: ["+string(hosts[1])+"]}\n"), forbidding("enforce", "/etc")...)); err != nil {
			t.Fatal(err)
		}
		refused("one host in scope", resource.ErrConfigPolicyBlocked)
		if latest := policyDecisions(t, f, assignment.ID)[0]; latest.BlockedHosts() != 1 || len(latest.Hosts) != 2 {
			t.Fatalf("scoped decision = %+v", latest)
		}

		// A database error fails closed.
		repository, broken := s.policyGate.configPolicies, errors.New("database is gone")
		setDependency(t, s, "configPolicies", unreadablePolicies{repository, broken})
		refused("database error", broken)
		setDependency(t, s, "configPolicies", repository)

		// An enforcing revision that cannot be read blocks every Host, also
		// those outside the scope it had.
		if _, err := f.stores.DB.ExecContext(ctx, `UPDATE config_policy_revisions SET document='{"rules":[{"id":"x","check":"newer"}]}' WHERE number=2`); err != nil {
			t.Fatal(err)
		}
		_, err = s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if !errors.Is(err, resource.ErrConfigPolicyBlocked) || !strings.Contains(err.Error(), "cannot be read") {
			t.Fatalf("unreadable = %v", err)
		}

		// An enforcing revision that is not broken allows, and says so with
		// the Operations. Publishing it released the plan.
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 2, forbidding("enforce", "/srv")); err != nil {
			t.Fatal(err)
		}
		before := len(policyDecisions(t, f, assignment.ID))
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); err != nil {
			t.Fatal(err)
		}
		decisions = policyDecisions(t, f, assignment.ID)
		if len(decisions) != before+1 || decisions[0].Outcome != resource.ConfigPolicyAllowed || decisions[0].BlockedHosts() != 0 ||
			len(decisions[0].Policies) != 1 || decisions[0].Policies[0].Revision != 3 {
			t.Fatalf("allowed = %+v", decisions)
		}
	})
}

func TestConfigPolicyThatDoesNotEnforceRecordsNothing(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 1)
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod"}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		for name, document := range map[string][]byte{
			"reports":   forbidding("report", "/etc"),
			"elsewhere": append([]byte("scope: {environments: [prod]}\n"), forbidding("enforce", "/etc")...),
		} {
			if _, err := s.CreateConfigPolicy(ctx, f.owner, name, document); err != nil {
				t.Fatal(name, err)
			}
		}
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); err != nil {
			t.Fatal(err)
		}
		if decisions := policyDecisions(t, f, assignment.ID); len(decisions) != 0 {
			t.Fatalf("decisions = %+v", decisions)
		}
	})
}

func TestConfigPolicyBlocksApproval(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		setRunApproval(s, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
		applied, err := applyConfig(t, f, f.operator, plan.ID, plan.Hash)
		if err != nil || len(applied) != 1 {
			t.Fatalf("applied = %+v, %v", applied, err)
		}
		if applied[0].Status.State != resource.OperationPendingApproval {
			t.Fatalf("not held: %+v", applied[0].Status)
		}
		policy, err := s.CreateConfigPolicy(ctx, f.owner, "no-etc", forbidding("enforce", "/etc"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApproveOperation(ctx, f.owner, applied[0].ID); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("approval = %v", err)
		}
		held, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, applied[0].ID)
		if err != nil || held.Status.State != resource.OperationPendingApproval || queuedIDs(t, f)[applied[0].ID] {
			t.Fatalf("blocked approval left %+v, %v", held, err)
		}
		if d := policyDecisions(t, f, assignment.ID); len(d) != 1 || d[0].Path != resource.ConfigPolicyPathApproval ||
			d[0].Outcome != resource.ConfigPolicyBlocked || d[0].Actor.UserID != f.owner.UserID {
			t.Fatalf("decisions = %+v", d)
		}

		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 1, forbidding("enforce", "/srv")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApproveOperation(ctx, f.owner, applied[0].ID); err != nil || !queuedIDs(t, f)[applied[0].ID] {
			t.Fatalf("approval once allowed = %v", err)
		}
		if d := policyDecisions(t, f, assignment.ID); len(d) != 2 || d[0].Outcome != resource.ConfigPolicyAllowed {
			t.Fatalf("decisions = %+v", d)
		}

		// Only the latest decisions are kept, and they outlive the assignment.
		next := policyDecisions(t, f, assignment.ID)[0]
		for i := range resource.MaxConfigPolicyDecisions {
			if next.ID, err = resource.NewResourceID(); err != nil {
				t.Fatal(err)
			}
			next.AssignmentVersion, next.DecidedAt = uint64(i+100), next.DecidedAt.Add(time.Second)
			if err := s.policyGate.configPolicies.RecordConfigPolicyDecision(ctx, &next); err != nil {
				t.Fatal(err)
			}
		}
		kept, err := s.policyGate.configPolicies.ListConfigPolicyDecisions(ctx, f.owner.WorkspaceID, assignment.ID, resource.MaxPageSize)
		if err != nil || len(kept) != resource.MaxConfigPolicyDecisions || kept[len(kept)-1].AssignmentVersion != 100 {
			t.Fatalf("kept %d, %v", len(kept), err)
		}
		if other, err := s.policyGate.configPolicies.ListConfigPolicyDecisions(ctx, f.owner.WorkspaceID+1, assignment.ID, 0); err != nil || len(other) != 0 {
			t.Fatalf("another workspace = %+v, %v", other, err)
		}
	})
}

func TestListConfigPolicyDecisions(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })

		none, err := s.ListConfigPolicyDecisions(ctx, f.operator, "motd")
		if err != nil || none == nil || len(none) != 0 {
			t.Fatalf("before any policy = %+v, %v", none, err)
		}
		policy, err := s.CreateConfigPolicy(ctx, f.owner, "no-etc", forbidding("enforce", "/etc"))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("apply = %v", err)
		}
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 1, forbidding("enforce", "/srv")); err != nil {
			t.Fatal(err)
		}
		if _, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); err != nil {
			t.Fatalf("apply = %v", err)
		}

		// By name or ID, newest first.
		for _, ref := range []string{"motd", string(assignment.ID)} {
			found, err := s.ListConfigPolicyDecisions(ctx, f.operator, ref)
			if err != nil || len(found) != 2 || found[0].Outcome != resource.ConfigPolicyAllowed || found[1].Outcome != resource.ConfigPolicyBlocked {
				t.Fatalf("%s: decisions = %+v, %v", ref, found, err)
			}
		}
		if _, err := s.ListConfigPolicyDecisions(ctx, f.operator, "absent"); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Fatalf("unknown assignment = %v", err)
		}
		// Another workspace sees nothing of it.
		stranger := f.owner
		stranger.WorkspaceID++
		if _, err := s.ListConfigPolicyDecisions(ctx, stranger, string(assignment.ID)); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Fatalf("other workspace = %v", err)
		}
		if _, err := s.ListConfigPolicyDecisions(ctx, domain.Principal{UserID: 1, WorkspaceID: f.owner.WorkspaceID}, "motd"); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("no role = %v", err)
		}
	})
}
