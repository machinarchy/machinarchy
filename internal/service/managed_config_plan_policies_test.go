package service

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigPlanShowsPolicyViolations(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		policy, err := s.CreateConfigPolicy(ctx, f.owner, "limits",
			[]byte("rules:\n  - {id: etc, check: forbidden_path, paths: [/etc]}\n  - {id: targets, check: max_targets, limit: 5}\n"))
		if err != nil {
			t.Fatal(err)
		}
		answer := func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} }

		plan := observedPlan(t, f, "motd", answer)
		violation := func(rule, check, item string) resource.ConfigPolicyViolation {
			return resource.ConfigPolicyViolation{PolicyID: policy.ID, Name: "limits", Revision: 1, RuleID: rule, Check: check, ItemID: item}
		}
		want := &ConfigPlanPoliciesView{Evaluated: true,
			Policies: []resource.ConfigPolicyEvaluation{{PolicyID: policy.ID, Name: "limits", Revision: 1}},
			Violations: []resource.ConfigPolicyViolation{violation("etc", resource.CheckForbiddenPath, "motd"),
				violation("targets", resource.CheckMaxTargets, "")},
			TotalViolations: 2}
		if !reflect.DeepEqual(plan.ConfigPolicies, want) {
			t.Fatalf("config policies = %+v, want %+v", plan.ConfigPolicies, want)
		}
		// Everyone who reads the plan sees them.
		if read, err := s.GetConfigPlan(ctx, f.reader, plan.ID); err != nil || read.Hash != "" || !reflect.DeepEqual(read.ConfigPolicies, want) {
			t.Fatalf("reader = %+v, %v", read, err)
		}

		// The hash is that of the plan without any result.
		stored, err := s.configReader.configurations.GetConfigPlan(ctx, f.owner.WorkspaceID, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		bare, err := configPlanHash(stored, plan.Hosts)
		if err != nil || bare != plan.Hash || !strings.HasPrefix(bare, "sha256:") {
			t.Fatalf("hash = %q, without policies %q, %v", plan.Hash, bare, err)
		}

		// A later revision does not change a stored plan.
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 1, configPolicyDocument(200)); err != nil {
			t.Fatal(err)
		}
		if read, err := s.GetConfigPlan(ctx, f.operator, plan.ID); err != nil || read.Hash != plan.Hash || !reflect.DeepEqual(read.ConfigPolicies, want) {
			t.Fatalf("after publishing = %+v, %v", read, err)
		}

		// A violating plan applies like any other.
		operations, err := applyConfig(t, f, f.operator, plan.ID, plan.Hash)
		if err != nil || len(operations) != 1 {
			t.Fatalf("apply = %d operations, %v", len(operations), err)
		}

		// The next plan reads the latest revision, which nothing here breaks.
		assign(t, f, "other", domain.TargetRule{All: true}, "issue")
		next, err := s.PlanConfigAssignment(ctx, f.operator, "other")
		if err != nil || next.ConfigPolicies == nil || !next.ConfigPolicies.Evaluated || next.ConfigPolicies.TotalViolations != 0 ||
			len(next.ConfigPolicies.Policies) != 1 || next.ConfigPolicies.Policies[0].Revision != 2 {
			t.Fatalf("next = %+v, %v", next, err)
		}

		// A plan made without evaluating says so.
		repository := s.policyGate.configPolicies
		setDependency(t, s, "configPolicies", nil)
		assign(t, f, "third", domain.TargetRule{All: true}, "hosts")
		unevaluated, err := s.PlanConfigAssignment(ctx, f.operator, "third")
		setDependency(t, s, "configPolicies", repository)
		if err != nil || unevaluated.ConfigPolicies == nil || unevaluated.ConfigPolicies.Evaluated {
			t.Fatalf("unevaluated = %+v, %v", unevaluated, err)
		}

		// The result goes with its plan.
		if result, err := s.configReader.configurations.GetConfigPolicyResult(ctx, f.owner.WorkspaceID+1, plan.ID); err != nil || result != nil {
			t.Fatalf("other workspace = %+v, %v", result, err)
		}
		if err := s.DeleteConfigAssignment(ctx, f.operator, assignment.ID, assignment.ResourceVersion); err != nil {
			t.Fatal(err)
		}
		if result, err := s.configReader.configurations.GetConfigPolicyResult(ctx, f.owner.WorkspaceID, plan.ID); err != nil || result != nil {
			t.Fatalf("after deleting the assignment = %+v, %v", result, err)
		}
	})
}
