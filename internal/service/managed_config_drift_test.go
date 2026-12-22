package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestCheckConfigAssignment(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := domain.WithAuditActor(context.Background(), domain.AuditActor{Source: "drift-check"})
		s := f.service
		approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
		now := time.Now().UTC()

		entry, err := s.CheckConfigAssignment(ctx, assignment, now)
		if err != nil || entry == nil || entry.Outcome != resource.ReconcileObserving || entry.PlanID == "" || entry.AssignmentID != assignment.ID {
			t.Fatalf("first check = %+v, %v", entry, err)
		}
		// The check is an ordinary plan with no creator, audited as the Control Manager's.
		plan, err := f.stores.ResourceHosts.(resource.ConfigurationRepository).GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil || plan.CreatedBy != (resource.ActorRef{}) || len(plan.Hosts) != 2 {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
		for _, host := range plan.Hosts {
			input := planInput(t, f, host.OperationID)
			if len(input.Items) != 1 || len(input.FingerprintKey) == 0 {
				t.Fatalf("observe input = %+v", input)
			}
			op, err := f.stores.Operations.GetOperation(ctx, assignment.WorkspaceID, host.OperationID)
			if err != nil || op.CreatedBy != (resource.ActorRef{}) {
				t.Fatalf("operation = %+v, %v", op, err)
			}
		}
		events := auditActions(t, f, domain.AuditConfigAssignmentPlanned)
		if len(events) != 1 || events[0].Source != "drift-check" || events[0].ActorUserID != 0 {
			t.Fatalf("audit = %+v", events)
		}

		// While its plan runs, the assignment is not checked again, and nothing is recorded.
		again, err := s.CheckConfigAssignment(ctx, assignment, now.Add(time.Hour))
		if err != nil || again != nil {
			t.Fatalf("check while a plan runs = %+v, %v", again, err)
		}
		list, err := history.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, 10)
		if err != nil || len(list) != 1 || list[0].ID != entry.ID {
			t.Fatalf("history = %+v, %v", list, err)
		}

		// An assignment that changed since it was read is not checked on stale data.
		stale := *assignment
		stale.ResourceVersion += 5
		if got, err := s.CheckConfigAssignment(ctx, &stale, now); err != nil || got != nil {
			t.Fatalf("stale check = %+v, %v", got, err)
		}

		// A rule that matches no Host is recorded as refused, with its reason.
		// The service refuses such a rule when it is created; hosts can leave it later.
		empty, err := resource.NewConfigAssignment(assignment.WorkspaceID, "nothing", resource.ConfigAssignmentSpec{ConfigurationID: assignment.ConfigurationID,
			Revision: 1, Targets: domain.TargetRule{Selector: "role=nowhere"}, MaxTargets: 5}, f.operator.UserID, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.(resource.ConfigurationRepository).CreateConfigAssignment(ctx, empty); err != nil {
			t.Fatal(err)
		}
		refused, err := s.CheckConfigAssignment(ctx, empty, now)
		if err != nil || refused == nil || refused.Outcome != resource.ReconcileRefused || refused.PlanID != "" || refused.Message == "" {
			t.Fatalf("refused check = %+v, %v", refused, err)
		}
		// A refusal is due again only after the interval, so it never loops.
		if due, err := history.ListConfigAssignmentsDueForCheck(ctx, assignment.WorkspaceID, now.Add(-time.Minute), "", 10); err != nil || len(due) != 0 {
			t.Fatalf("due right after the checks = %+v, %v", due, err)
		}
		if due, err := history.ListConfigAssignmentsDueForCheck(ctx, assignment.WorkspaceID, now.Add(time.Minute), "", 10); err != nil || len(due) != 2 {
			t.Fatalf("due after the interval = %+v, %v", due, err)
		}

		// Only detect and enforce mode are checked.
		unknown := *assignment
		unknown.Mode = "apply"
		if _, err := s.CheckConfigAssignment(ctx, &unknown, now); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("unknown mode = %v", err)
		}
	})
}

// An early check is made when the assignment changed or a Host it matches had
// an event, and not for an event on another Host (vision F5).
func TestCheckTriggeredConfigAssignment(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		hosts := approvalHosts(t, f, 1)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
		facts := f.stores.Operations.(resource.HostFactsRepository)
		now := time.Now().UTC()
		triggered := func(a *resource.ConfigAssignment) *resource.ConfigReconciliation {
			t.Helper()
			entry, err := f.service.CheckTriggeredConfigAssignment(ctx, a, now.Add(time.Minute))
			if err != nil {
				t.Fatal(err)
			}
			return entry
		}
		if entry := triggered(assignment); entry != nil {
			t.Fatalf("never checked = %+v", entry)
		}
		// A refused entry stands for an earlier check with no plan still running.
		previous, err := resource.NewConfigReconciliation(assignment, nil, "earlier", now)
		if err != nil {
			t.Fatal(err)
		}
		if err := history.RecordConfigReconciliation(ctx, previous); err != nil {
			t.Fatal(err)
		}
		if entry := triggered(assignment); entry != nil {
			t.Fatalf("nothing happened = %+v", entry)
		}
		if err := facts.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: assignment.WorkspaceID, HostID: hosts[0], CollectedAt: now,
			OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 1}); err != nil {
			t.Fatal(err)
		}
		elsewhere := *assignment
		elsewhere.Targets = domain.TargetRule{Selector: "role=nowhere"}
		if entry := triggered(&elsewhere); entry != nil {
			t.Fatalf("event on a Host the rule does not match = %+v", entry)
		}
		entry := triggered(assignment)
		if entry == nil || entry.Outcome != resource.ReconcileObserving {
			t.Fatalf("check after an event = %+v", entry)
		}
		// The event is covered by that check: it does not cause another.
		if again := triggered(assignment); again != nil {
			t.Fatalf("second check for one event = %+v", again)
		}
	})
}
