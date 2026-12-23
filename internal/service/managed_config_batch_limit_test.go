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

// limitedPlan plans a change of three Hosts for an assignment that may change
// at most limit of them at once.
func limitedPlan(t *testing.T, f *managedFixture, limit int) (*resource.ConfigAssignment, *ConfigPlanView) {
	t.Helper()
	setDependency(t, f.service, "identities", f.stores.Access)
	approvalHosts(t, f, 3)
	configuration, err := f.service.CreateConfiguration(context.Background(), f.operator, "motd", fileDocument("motd"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	spec := detect(configuration.ID, 1, 3)
	spec.Targets = domain.TargetRule{All: true}
	spec.MaxBatchSize = limit
	assignment, err := f.service.CreateConfigAssignment(context.Background(), f.operator, "motd", spec, "")
	if err != nil {
		t.Fatal(err)
	}
	plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
	return assignment, plan
}

// The exit check of vision G3 for limits: nothing that would change more Hosts
// at once than maxBatchSize starts.
func TestMaxBatchSizeLimitsAppliesAndRollouts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		_, plan := limitedPlan(t, f, 2)
		queued := len(queuedIDs(t, f))

		if _, err := f.service.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("an apply over the limit: %v", err)
		}
		for name, settings := range map[string]resource.ConfigRolloutSettings{
			"batch":  {BatchSize: 3},
			"canary": {BatchSize: 1, CanarySize: 3},
		} {
			if _, err := f.service.StartConfigRollout(ctx, f.operator, plan.ID, plan.Hash, settings); !errors.Is(err, domain.ErrInvalidInput) {
				t.Fatalf("a %s over the limit: %v", name, err)
			}
		}
		if got := len(queuedIDs(t, f)); got != queued {
			t.Fatalf("a refused request queued Operations: %d, was %d", got, queued)
		}
		if _, err := f.service.StartConfigRollout(ctx, f.operator, plan.ID, plan.Hash, resource.ConfigRolloutSettings{BatchSize: 2}); err != nil {
			t.Fatalf("a rollout at the limit: %v", err)
		}
	})
}

func TestMaxBatchSizeAllowsAnApplyAtTheLimit(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	_, plan := limitedPlan(t, f, 3)
	if _, err := f.service.ApplyConfigPlan(context.Background(), f.operator, plan.ID, plan.Hash); err != nil {
		t.Fatal(err)
	}
}

// The limit is checked again before each batch: a stored rollout with a larger
// batch than the assignment allows pauses and sends nothing.
func TestMaxBatchSizeIsCheckedBeforeABatch(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		assignment, view := limitedPlan(t, f, 1)
		plan, err := f.service.configReader.configurations.GetConfigPlan(ctx, f.owner.WorkspaceID, view.ID)
		if err != nil {
			t.Fatal(err)
		}
		changes := map[resource.ID][]resource.ConfigRolloutItem{}
		detailed, err := f.service.configPlanView(ctx, plan, true)
		if err != nil {
			t.Fatal(err)
		}
		for id, planned := range plannedChanges(detailed) {
			for _, change := range planned {
				changes[id] = append(changes[id], resource.ConfigRolloutItem{ID: change.itemID, Fingerprint: change.fingerprint})
			}
		}
		unlimited := *assignment
		unlimited.MaxBatchSize = 0
		rollout, err := resource.NewConfigRollout(&unlimited, plan, changes, resource.ConfigRolloutSettings{BatchSize: 2},
			resource.ActorRef{UserID: f.operator.UserID}, nil, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.service.ConfigRolloutService.rollouts.CreateConfigRollout(ctx, plan, rollout); err != nil {
			t.Fatal(err)
		}
		queued := len(queuedIDs(t, f))
		got, _ := stepRollout(t, f, rollout.ID, time.Now())
		if got.State != resource.RolloutPaused || got.ReleasedBatch != 0 || got.Reason == "" || len(queuedIDs(t, f)) != queued {
			t.Fatalf("rollout = %+v", got)
		}
	})
}

func TestMaxBatchSizeValidation(t *testing.T) {
	t.Parallel()
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	valid := resource.ConfigAssignmentSpec{ConfigurationID: id, Revision: 1, MaxTargets: 3, Targets: domain.TargetRule{All: true}}
	for name, change := range map[string]func(*resource.ConfigAssignmentSpec){
		"negative":  func(s *resource.ConfigAssignmentSpec) { s.MaxBatchSize = -1 },
		"too large": func(s *resource.ConfigAssignmentSpec) { s.MaxBatchSize = resource.MaxOperationTargets + 1 },
		"enforce":   func(s *resource.ConfigAssignmentSpec) { s.MaxBatchSize, s.Mode = 1, resource.ModeEnforce },
	} {
		spec := valid
		change(&spec)
		if err := spec.Validate(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		}
	}
	valid.MaxBatchSize = 1
	if err := valid.Validate(); err != nil {
		t.Errorf("a limit in detect mode: %v", err)
	}
}
