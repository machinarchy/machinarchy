package service

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestConfigProvenance(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		s.auditTrail = f.stores.Audit
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })

		// A plan that was never applied still names its revision and people.
		trace, err := s.GetConfigPlanProvenance(ctx, f.reader, plan.ID)
		if err != nil || len(trace.Applies) != 0 || trace.Revision.Number != 1 || trace.Revision.CreatedBy != f.operator.UserID ||
			trace.Revision.SHA256 == "" || trace.Plan.CreatedBy.UserID != f.operator.UserID || trace.AssignmentID != assignment.ID {
			t.Fatalf("before an apply = %+v, %v", trace, err)
		}

		// Two applies of one plan: the older one is not lost.
		var operations []resource.ID
		for range 2 {
			applied, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
			if err != nil {
				t.Fatal(err)
			}
			id := applied.Hosts[0].OperationID
			operations = append(operations, id)
			finishObserve(t, f, id, func(resource.ID) (resource.TargetState, resource.TargetResult) {
				return resource.TargetFailed, resource.TargetResult{ErrorClass: resource.ErrorClassItemsFailed}
			})
		}
		trace, err = s.GetConfigPlanProvenance(ctx, f.owner, plan.ID)
		if err != nil || len(trace.Applies) != 2 || !trace.AuditIncluded || trace.Truncated {
			t.Fatalf("after two applies = %+v, %v", trace, err)
		}
		for i, apply := range trace.Applies {
			want := operations[len(operations)-1-i] // newest first
			if apply.CreatedBy.UserID != f.operator.UserID || len(apply.Operations) != 1 || apply.Operations[0].ID != want ||
				len(apply.Operations[0].Hosts) != 1 {
				t.Errorf("apply %d = %+v", i, apply)
			}
		}

		// The audit chain covers the revision, the plan and both applies, in order.
		count := func(action string) int {
			n := 0
			for _, event := range trace.Events {
				if event.Action == action {
					n++
				}
			}
			return n
		}
		if count(domain.AuditConfigurationCreated) != 1 || count(domain.AuditConfigAssignmentPlanned) != 1 ||
			count(domain.AuditConfigAssignmentApplied) != 2 {
			t.Errorf("events = %+v", trace.Events)
		}
		for _, id := range operations {
			if !slices.ContainsFunc(trace.Events, func(e domain.AuditEvent) bool { return e.TargetID == string(id) }) {
				t.Errorf("no event of Operation %s", id)
			}
		}
		if !slices.IsSortedFunc(trace.Events, func(a, b domain.AuditEvent) int { return int(a.ID - b.ID) }) {
			t.Errorf("events are out of chain order: %+v", trace.Events)
		}

		// Another plan's events stay out.
		other := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
		second, err := s.GetConfigPlanProvenance(ctx, f.owner, other.ID)
		if err != nil || len(second.Applies) != 0 || slices.ContainsFunc(second.Events, func(e domain.AuditEvent) bool {
			return e.Details["plan_id"] == string(plan.ID)
		}) {
			t.Errorf("other plan = %+v, %v", second, err)
		}

		// From an Operation back to the same plan.
		fromOperation, err := s.GetOperationProvenance(ctx, f.reader, operations[0])
		if err != nil || fromOperation.Plan.ID != plan.ID || len(fromOperation.Applies) != 2 {
			t.Fatalf("from an Operation = %+v, %v", fromOperation, err)
		}
		if _, err := s.GetOperationProvenance(ctx, f.reader, plan.Hosts[0].OperationID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("an observation is not an apply: %v", err)
		}

		// Only an owner's session sees audit events.
		token := f.owner
		token.APITokenID = 7
		for _, principal := range []domain.Principal{f.reader, f.operator, token} {
			view, err := s.GetConfigPlanProvenance(ctx, principal, plan.ID)
			if err != nil || view.AuditIncluded || len(view.Events) != 0 {
				t.Errorf("%s sees audit events: %+v, %v", principal.Role, view, err)
			}
		}
		if _, err := s.GetConfigPlanProvenance(ctx, domain.Principal{}, plan.ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("nobody = %v", err)
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		if _, err := s.GetConfigPlanProvenance(ctx, elsewhere, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace = %v", err)
		}
		if _, err := s.GetOperationProvenance(ctx, elsewhere, operations[0]); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace Operation = %v", err)
		}
	})
}

// Deleting the assignment and its Configuration keeps what was applied
// traceable, and only that.
func TestConfigProvenanceSurvivesDeletion(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		s.auditTrail = f.stores.Audit
		approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		observe := func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} }
		plan := observedPlan(t, f, "motd", observe)
		var operations []resource.ID
		for range 2 {
			applied, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
			if err != nil {
				t.Fatal(err)
			}
			operations = append(operations, applied.Hosts[0].OperationID)
			finishObserve(t, f, applied.Hosts[0].OperationID, answerWith(compliant("motd")))
		}
		unapplied := observedPlan(t, f, "motd", observe)
		before, err := s.GetConfigPlanProvenance(ctx, f.owner, plan.ID)
		if err != nil {
			t.Fatal(err)
		}

		if err := s.configReader.configurations.DeleteConfigAssignment(ctx, f.owner.WorkspaceID, assignment.ID, assignment.ResourceVersion+1); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("stale delete = %v", err)
		}
		if err := s.configReader.configurations.DeleteConfigAssignment(ctx, f.owner.WorkspaceID, assignment.ID, assignment.ResourceVersion); err != nil {
			t.Fatal(err)
		}
		if err := s.configReader.configurations.DeleteConfiguration(ctx, f.owner.WorkspaceID, assignment.ConfigurationID, 1); err != nil {
			t.Fatal(err)
		}

		for name, read := range map[string]func() (*ConfigProvenance, error){
			"by plan":      func() (*ConfigProvenance, error) { return s.GetConfigPlanProvenance(ctx, f.owner, plan.ID) },
			"by Operation": func() (*ConfigProvenance, error) { return s.GetOperationProvenance(ctx, f.owner, operations[0]) },
		} {
			trace, err := read()
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			if trace.Plan != before.Plan || trace.AssignmentID != assignment.ID || trace.Revision.SHA256 != before.Revision.SHA256 ||
				trace.Revision.CreatedBy != f.operator.UserID || !trace.Revision.CreatedAt.Equal(before.Revision.CreatedAt) {
				t.Errorf("%s = %+v, want %+v", name, trace, before)
			}
			if len(trace.Applies) != 2 || trace.Applies[0].Operations[0].ID != operations[1] || trace.Applies[1].Operations[0].ID != operations[0] ||
				trace.Applies[1].CreatedBy.UserID != f.operator.UserID {
				t.Errorf("%s applies = %+v", name, trace.Applies)
			}
			if len(trace.Events) != len(before.Events) {
				t.Errorf("%s events = %d, want %d", name, len(trace.Events), len(before.Events))
			}
		}

		// Everything but provenance sees the plan as gone, as before.
		if _, err := s.GetConfigPlan(ctx, f.owner, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("plan = %v", err)
		}
		if _, err := s.GetConfigApply(ctx, f.owner, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("apply = %v", err)
		}
		if _, err := s.configReader.configurations.GetConfigPlanByApplyOperation(ctx, f.owner.WorkspaceID, operations[0]); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("an Operation of a deleted assignment keeps no authority: %v", err)
		}
		// A plan that changed nothing is not kept.
		if _, err := s.GetConfigPlanProvenance(ctx, f.owner, unapplied.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("unapplied plan = %v", err)
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		if _, err := s.GetConfigPlanProvenance(ctx, elsewhere, plan.ID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace = %v", err)
		}
		if _, err := s.GetOperationProvenance(ctx, elsewhere, operations[0]); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("other workspace Operation = %v", err)
		}
	})
}
