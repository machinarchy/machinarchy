package service

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func gated(batch, delay int) resource.ConfigRolloutSettings {
	return resource.ConfigRolloutSettings{BatchSize: batch, HealthGate: &resource.ConfigRolloutHealthGate{DelaySeconds: &delay}}
}

// gateWaiting releases the first batch, lets it succeed and steps once more, so
// that the gate waits from now.
func gateWaiting(t *testing.T, f *managedFixture, settings resource.ConfigRolloutSettings, now time.Time) *resource.ConfigRollout {
	t.Helper()
	id := startRolloutWith(t, f, 2, settings, nil).ID
	rollout, _ := stepRollout(t, f, id, now)
	finishBatch(t, f, rollout, resource.TargetSucceeded)
	rollout, _ = stepRollout(t, f, id, now)
	if gate := rollout.Gate(1); gate == nil || gate.State != resource.RolloutGateWaiting || rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
		t.Fatalf("after batch 1 = %+v", rollout)
	}
	return rollout
}

// gateChecking also starts the check and returns its Operation.
func gateChecking(t *testing.T, f *managedFixture, now time.Time) (*resource.ConfigRollout, resource.ID) {
	t.Helper()
	rollout := gateWaiting(t, f, gated(1, 0), now)
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	gate := rollout.Gate(1)
	if gate == nil || gate.State != resource.RolloutGateChecking || len(gate.OperationIDs) != 1 || len(queuedIDs(t, f)) != 1 {
		t.Fatalf("check = %+v, queued %v", rollout, queuedIDs(t, f))
	}
	return rollout, gate.OperationIDs[0]
}

func TestConfigRolloutHealthGatePasses(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		rollout := gateWaiting(t, f, gated(1, 60), now)
		id := rollout.ID
		// The delay is not over.
		if early, changed := stepRollout(t, f, id, now.Add(59*time.Second)); changed || early.Gate(1).State != resource.RolloutGateWaiting {
			t.Fatalf("early = %+v", early)
		}
		rollout, _ = stepRollout(t, f, id, now.Add(time.Minute))
		gate := rollout.Gate(1)
		if gate.State != resource.RolloutGateChecking || rollout.ReleasedBatch != 1 {
			t.Fatalf("check = %+v", rollout)
		}
		op, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, gate.OperationIDs[0])
		if err != nil || op.Spec.Task.Name != agentv1.TaskConfigObserve || op.OwnerID != id || op.Status.State != resource.OperationQueued ||
			len(op.Spec.Targets) != 1 || op.Spec.Targets[0].HostID != rollout.Hosts[0].Target.HostID {
			t.Fatalf("gate Operation = %+v, %v", op, err)
		}
		// Its secrets resolve through the rollout's plan, while it is checking.
		if plan, err := f.service.configReader.configurations.GetConfigPlanByGateOperation(ctx, f.owner.WorkspaceID, op.ID); err != nil || plan.ID != rollout.PlanID {
			t.Fatalf("plan of the gate Operation = %+v, %v", plan, err)
		}
		if _, err := f.service.configReader.configurations.GetConfigPlanByGateOperation(ctx, f.owner.WorkspaceID, rollout.Hosts[0].OperationID); !errors.Is(err, resource.ErrConfigPlanNotFound) {
			t.Errorf("plan of a batch Operation = %v", err)
		}
		if again, changed := stepRollout(t, f, id, now.Add(2*time.Minute)); changed || again.ReleasedBatch != 1 {
			t.Fatalf("step while checking = %+v", again)
		}
		finishObserve(t, f, op.ID, answerWith(compliant("motd")))
		rollout, _ = stepRollout(t, f, id, now.Add(2*time.Minute))
		if rollout.Gate(1).State != resource.RolloutGatePassed || rollout.ReleasedBatch != 1 {
			t.Fatalf("passed = %+v", rollout)
		}
		rollout, _ = stepRollout(t, f, id, now.Add(2*time.Minute))
		if rollout.ReleasedBatch != 2 {
			t.Fatalf("second batch = %+v", rollout)
		}
		// The last batch has no gate.
		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now.Add(2*time.Minute))
		if rollout.State != resource.RolloutCompleted || len(rollout.Gates) != 1 {
			t.Fatalf("end = %+v", rollout)
		}
		for action, want := range map[string]int{domain.AuditConfigAssignmentRolloutGateStarted: 1,
			domain.AuditConfigAssignmentRolloutGatePassed: 1, domain.AuditConfigAssignmentRolloutGateFailed: 0} {
			if events := auditActions(t, f, action); len(events) != want {
				t.Errorf("%s events = %d, want %d", action, len(events), want)
			}
		}
	})
}

func TestConfigRolloutHealthGateFailsClosed(t *testing.T) {
	t.Parallel()
	failedItem := configv1.ItemResult{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusFailed,
		Error: &configv1.ItemError{Class: configv1.ClassIOError}}
	for _, test := range []struct {
		name   string
		answer func(resource.ID) (resource.TargetState, resource.TargetResult)
		class  string
	}{
		{"an item drifted", answerWith(drifted("motd")), rolloutNotCompliant},
		{"an item failed", answerWith(failedItem), rolloutNotCompliant},
		{"the answer is not of the items", answerWith(compliant("other")), string(resource.ErrorClassInvalidResult)},
		{"the target failed", func(resource.ID) (resource.TargetState, resource.TargetResult) {
			return resource.TargetFailed, resource.TargetResult{ErrorClass: "unreachable"}
		}, "unreachable"},
		{"no result in time", nil, rolloutNoResult},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newManagedFixture(t)
			now := time.Now()
			rollout, op := gateChecking(t, f, now)
			at := now
			if test.answer != nil {
				finishObserve(t, f, op, test.answer)
			} else {
				if early, changed := stepRollout(t, f, rollout.ID, now.Add(resource.ConfigRolloutGateTimeout-time.Second)); changed {
					t.Fatalf("before the results are due = %+v", early)
				}
				at = now.Add(resource.ConfigRolloutGateTimeout)
			}
			got, _ := stepRollout(t, f, rollout.ID, at)
			gate := got.Gate(1)
			if got.State != resource.RolloutPaused || got.Reason == "" || got.ReleasedBatch != 1 || got.TotalFailures != 0 ||
				gate.State != resource.RolloutGateFailed || len(gate.FailedHosts) != 1 || gate.FailedHosts[0].ErrorClass != test.class ||
				got.Hosts[0].State != resource.RolloutHostSucceeded || got.Hosts[1].State != resource.RolloutHostPending {
				t.Fatalf("rollout = %+v, gate %+v", got, gate)
			}
			if len(auditActions(t, f, domain.AuditConfigAssignmentRolloutGateFailed)) != 1 {
				t.Error("the failure is not audited")
			}
			if again, changed := stepRollout(t, f, rollout.ID, at.Add(time.Minute)); changed || again.ReleasedBatch != 1 {
				t.Fatalf("a failed gate moved: %+v", again)
			}
		})
	}
}

// Resume runs the same gate again; a result from before a pause counts for
// nothing.
func TestConfigRolloutHealthGateRunsAgainAfterResume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	now := time.Now()
	rollout, first := gateChecking(t, f, now)
	if _, err := f.service.PauseConfigRollout(ctx, f.operator, rollout.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.configReader.configurations.GetConfigPlanByGateOperation(ctx, f.owner.WorkspaceID, first); !errors.Is(err, resource.ErrConfigPlanNotFound) {
		t.Errorf("plan of a paused gate = %v", err)
	}
	finishObserve(t, f, first, answerWith(compliant("motd")))
	if got, changed := stepRollout(t, f, rollout.ID, now); changed || got.ReleasedBatch != 1 {
		t.Fatalf("paused = %+v", got)
	}
	view, err := f.service.ResumeConfigRollout(ctx, f.operator, rollout.ID)
	if err != nil || view.Batches[0].Gate != nil {
		t.Fatalf("resume = %+v, %v", view, err)
	}
	got, _ := stepRollout(t, f, rollout.ID, now)
	got, _ = stepRollout(t, f, got.ID, now)
	gate := got.Gate(1)
	if got.ReleasedBatch != 1 || gate.State != resource.RolloutGateChecking || gate.OperationIDs[0] == first {
		t.Fatalf("after resume = %+v", got)
	}
}

// Nothing is sent when the checks of a release no longer hold, or a Host cannot
// be checked.
func TestConfigRolloutHealthGateSendsNothing(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	t.Run("the actor lost permission", func(t *testing.T) {
		f := newManagedFixture(t)
		rollout := gateWaiting(t, f, gated(1, 0), time.Now())
		if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, f.operator.WorkspaceID, f.operator.UserID, domain.RoleReader, 0); err != nil {
			t.Fatal(err)
		}
		got, _ := stepRollout(t, f, rollout.ID, time.Now())
		if got.State != resource.RolloutPaused || got.Reason == "" || got.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("rollout = %+v", got)
		}
	})
	t.Run("the Host changed", func(t *testing.T) {
		f := newManagedFixture(t)
		rollout := gateWaiting(t, f, gated(1, 0), time.Now())
		if _, err := f.stores.DB.ExecContext(ctx, `UPDATE managed_hosts SET generation=generation+1`); err != nil {
			t.Fatal(err)
		}
		got, _ := stepRollout(t, f, rollout.ID, time.Now())
		if got.State != resource.RolloutPaused || got.Gate(1).State != resource.RolloutGateFailed ||
			got.Gate(1).FailedHosts[0].ErrorClass != rolloutHostChanged || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("rollout = %+v", got)
		}
	})
	t.Run("no Host of the batch succeeded", func(t *testing.T) {
		f := newManagedFixture(t)
		settings := gated(1, 0)
		settings.FailureThreshold = 2
		id := startRolloutWith(t, f, 2, settings, nil).ID
		rollout, _ := stepRollout(t, f, id, time.Now())
		finishBatch(t, f, rollout, resource.TargetFailed)
		stepRollout(t, f, id, time.Now())
		got, _ := stepRollout(t, f, id, time.Now())
		if got.State != resource.RolloutPaused || got.Gate(1).State != resource.RolloutGateFailed || got.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("rollout = %+v", got)
		}
	})
}

// Replicas stepping at once send one check, and the stored gate outlives them.
func TestConfigRolloutHealthGateChecksOnce(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		rollout := gateWaiting(t, f, gated(1, 0), now)
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if _, _, err := f.service.StepConfigRollout(context.Background(), f.owner.WorkspaceID, rollout.ID, now); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if queued := queuedIDs(t, f); len(queued) != 1 || len(auditActions(t, f, domain.AuditConfigAssignmentRolloutGateStarted)) != 1 {
			t.Fatalf("queued = %v", queued)
		}
	})
}

func TestConfigRolloutHealthGateSettings(t *testing.T) {
	t.Parallel()
	assignment := &resource.ConfigAssignment{}
	plan := &resource.ConfigPlan{}
	changes := map[resource.ID][]resource.ConfigRolloutItem{"a": nil, "b": nil}
	for name, settings := range map[string]resource.ConfigRolloutSettings{
		"negative delay": gated(1, -1),
		"too long":       gated(1, resource.MaxRolloutGateDelaySeconds+1),
	} {
		// The plan holds no Hosts, so only a refusal of the settings is ErrInvalidInput.
		plan.Hosts = []resource.ConfigPlanHost{{Target: resource.OperationTargetSpec{HostID: "a"}}, {Target: resource.OperationTargetSpec{HostID: "b"}}}
		filled := map[resource.ID][]resource.ConfigRolloutItem{"a": {{ID: "x"}}, "b": {{ID: "x"}}}
		if _, err := resource.NewConfigRollout(assignment, plan, filled, settings, resource.ActorRef{}, nil, time.Now()); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s = %v", name, err)
		}
	}
	one := gated(len(changes), 0)
	filled := map[resource.ID][]resource.ConfigRolloutItem{"a": {{ID: "x"}}, "b": {{ID: "x"}}}
	if _, err := resource.NewConfigRollout(assignment, plan, filled, one, resource.ActorRef{}, nil, time.Now()); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("one batch = %v", err)
	}
	rollout, err := resource.NewConfigRollout(assignment, plan, filled,
		resource.ConfigRolloutSettings{BatchSize: 1, HealthGate: &resource.ConfigRolloutHealthGate{}}, resource.ActorRef{}, nil, time.Now())
	if err != nil || *rollout.HealthGate.DelaySeconds != resource.DefaultRolloutGateDelaySeconds {
		t.Fatalf("default delay = %+v, %v", rollout, err)
	}
}
