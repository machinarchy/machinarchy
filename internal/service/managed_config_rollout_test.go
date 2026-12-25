package service

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// startRollout stores a rollout of a fresh plan that changes n Hosts, as the
// operator. adjust, if set, changes it before it is stored.
func startRollout(t *testing.T, f *managedFixture, n, batch, threshold int, adjust func(*resource.ConfigRollout)) *resource.ConfigRollout {
	t.Helper()
	return startRolloutWith(t, f, n, resource.ConfigRolloutSettings{BatchSize: batch, FailureThreshold: threshold}, adjust)
}

func startRolloutWith(t *testing.T, f *managedFixture, n int, settings resource.ConfigRolloutSettings, adjust func(*resource.ConfigRollout)) *resource.ConfigRollout {
	t.Helper()
	ctx := context.Background()
	setDependency(t, f.service, "identities", f.stores.Access)
	approvalHosts(t, f, n)
	assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
	view := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
	plan, err := f.service.configReader.configurations.GetConfigPlan(ctx, f.owner.WorkspaceID, view.ID)
	if err != nil {
		t.Fatal(err)
	}
	detailed, err := f.service.configPlanView(ctx, plan, true)
	if err != nil {
		t.Fatal(err)
	}
	changes := map[resource.ID][]resource.ConfigRolloutItem{}
	for id, planned := range plannedChanges(detailed) {
		for _, change := range planned {
			changes[id] = append(changes[id], resource.ConfigRolloutItem{ID: change.itemID, Fingerprint: change.fingerprint})
		}
	}
	rollout, err := resource.NewConfigRollout(assignment, plan, changes, settings,
		resource.ActorRef{UserID: f.operator.UserID}, nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if adjust != nil {
		adjust(rollout)
	}
	if err := f.service.ConfigRolloutService.rollouts.CreateConfigRollout(ctx, plan, rollout); err != nil {
		t.Fatal(err)
	}
	return rollout
}

// stepRollout advances the rollout once and returns it as stored.
func stepRollout(t *testing.T, f *managedFixture, id resource.ID, now time.Time) (*resource.ConfigRollout, bool) {
	t.Helper()
	_, changed, err := f.service.StepConfigRollout(context.Background(), f.owner.WorkspaceID, id, now)
	if err != nil {
		t.Fatal(err)
	}
	rollout, err := f.service.ConfigRolloutService.rollouts.GetConfigRollout(context.Background(), f.owner.WorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	return rollout, changed
}

// finishBatch ends the Operations of the released batch with one target state.
func finishBatch(t *testing.T, f *managedFixture, rollout *resource.ConfigRollout, state resource.TargetState) {
	t.Helper()
	done := map[resource.ID]bool{}
	for _, host := range rollout.Hosts {
		if host.Batch != rollout.ReleasedBatch || host.OperationID == "" || done[host.OperationID] {
			continue
		}
		done[host.OperationID] = true
		finishObserve(t, f, host.OperationID, func(resource.ID) (resource.TargetState, resource.TargetResult) {
			if state == resource.TargetSucceeded {
				return state, resource.TargetResult{}
			}
			return state, resource.TargetResult{ErrorClass: resource.ErrorClassItemsFailed}
		})
	}
}

func activeRollouts(t *testing.T, f *managedFixture) int {
	t.Helper()
	keys, err := f.service.ConfigRolloutService.rollouts.ListActiveConfigRolloutKeys(context.Background(), resource.ConfigRolloutKey{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	return len(keys)
}

func TestConfigRolloutReleasesOneBatchAtATimeAndPauses(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		id := startRollout(t, f, 5, 2, 2, nil).ID
		now := time.Now()

		rollout, _ := stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutRunning || rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("first step = %+v, queued %v", rollout, queuedIDs(t, f))
		}
		op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, rollout.Hosts[0].OperationID)
		if err != nil || op.OwnerKind != resource.RolloutOwnerKind || op.OwnerID != id || len(op.Spec.Targets) != 2 ||
			op.Status.State != resource.OperationQueued || op.CreatedBy.UserID != f.operator.UserID {
			t.Fatalf("batch Operation = %+v, %v", op, err)
		}
		// The next batch waits for this one.
		if again, changed := stepRollout(t, f, id, now); changed || again.ReleasedBatch != 1 {
			t.Fatalf("step during a batch = %+v", again)
		}

		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.ReleasedBatch != 2 || rollout.Batches()[0].Succeeded != 2 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("second batch = %+v", rollout)
		}
		finishBatch(t, f, rollout, resource.TargetFailed)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutPaused || rollout.Reason == "" || rollout.Failures != 2 || rollout.ReleasedBatch != 2 ||
			rollout.Hosts[2].ErrorClass != string(resource.ErrorClassItemsFailed) || rollout.Hosts[4].State != resource.RolloutHostPending {
			t.Fatalf("at the threshold = %+v", rollout)
		}
		if again, changed := stepRollout(t, f, id, now); changed || again.State != resource.RolloutPaused || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("a paused rollout moved: %+v", again)
		}
		for action, want := range map[string]int{domain.AuditConfigAssignmentRolloutReleased: 2, domain.AuditConfigAssignmentRolloutPaused: 1} {
			if events := auditActions(t, f, action); len(events) != want {
				t.Errorf("%s events = %d, want %d", action, len(events), want)
			}
		}

		// Paused or not, it ends with its lifetime.
		rollout, _ = stepRollout(t, f, id, rollout.ExpiresAt)
		if rollout.State != resource.RolloutAborted || len(auditActions(t, f, domain.AuditConfigAssignmentRolloutAborted)) != 1 || activeRollouts(t, f) != 0 {
			t.Fatalf("expired = %+v", rollout)
		}
	})
}

// Failures in the last batch leave nothing to hold back.
func TestConfigRolloutCompletes(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		id := startRollout(t, f, 2, 1, 1, nil).ID
		now := time.Now()
		rollout, _ := stepRollout(t, f, id, now)
		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now)
		finishBatch(t, f, rollout, resource.TargetFailed)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutCompleted || rollout.TotalFailures != 1 || activeRollouts(t, f) != 0 ||
			len(auditActions(t, f, domain.AuditConfigAssignmentRolloutCompleted)) != 1 {
			t.Fatalf("rollout = %+v", rollout)
		}
		// All batches are one apply in the plan's provenance.
		trace, err := f.service.GetConfigPlanProvenance(context.Background(), f.operator, rollout.PlanID)
		if err != nil || len(trace.Applies) != 1 || trace.Applies[0].RolloutID != id || len(trace.Applies[0].Operations) != 2 {
			t.Fatalf("provenance = %+v, %v", trace, err)
		}
	})
}

// An aborted rollout still records what its released Hosts report.
func TestConfigRolloutRecordsResultsAfterAbort(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	id := startRollout(t, f, 2, 1, 1, nil).ID
	rollout, _ := stepRollout(t, f, id, time.Now())
	rollout, _ = stepRollout(t, f, id, rollout.ExpiresAt)
	if rollout.State != resource.RolloutAborted || activeRollouts(t, f) != 1 {
		t.Fatalf("aborted with a batch running = %+v", rollout)
	}
	finishBatch(t, f, rollout, resource.TargetSucceeded)
	rollout, _ = stepRollout(t, f, id, rollout.ExpiresAt)
	if rollout.State != resource.RolloutAborted || rollout.Hosts[0].State != resource.RolloutHostSucceeded || activeRollouts(t, f) != 0 {
		t.Fatalf("after the result = %+v", rollout)
	}
}

// Replicas stepping the same rollout at once release a batch once.
func TestConfigRolloutReleasesABatchOnce(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		id := startRollout(t, f, 3, 1, 1, nil).ID
		stale, err := f.service.ConfigRolloutService.rollouts.GetConfigRollout(ctx, f.owner.WorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for range 6 {
			wg.Go(func() {
				if _, _, err := f.service.StepConfigRollout(ctx, f.owner.WorkspaceID, id, time.Now()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if queued := queuedIDs(t, f); len(queued) != 1 || len(auditActions(t, f, domain.AuditConfigAssignmentRolloutReleased)) != 1 {
			t.Fatalf("queued = %v", queued)
		}
		// A writer that read before the release writes nothing.
		stale.State, stale.Reason = resource.RolloutPaused, "late"
		if err := f.service.ConfigRolloutService.rollouts.CommitConfigRollout(ctx, stale, 1, nil); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("stale write = %v", err)
		}
	})
}

// Whatever no longer holds at release time stops the rollout before anything
// is sent.
func TestConfigRolloutFailsClosed(t *testing.T) {
	t.Parallel()
	approved := func(by int) func(*resource.ConfigRollout) {
		return func(r *resource.ConfigRollout) {
			r.Approval = &resource.OperationApproval{ExpiresAt: time.Now().Add(time.Hour), Decision: resource.ApprovalApproved, DecidedByUserID: by}
		}
	}
	demote := func(t *testing.T, f *managedFixture, who domain.Principal) {
		t.Helper()
		if err := f.stores.Users.UpdateWorkspaceMemberRole(context.Background(), who.WorkspaceID, who.UserID, domain.RoleReader, 0); err != nil {
			t.Fatal(err)
		}
	}
	requireApproval := func(f *managedFixture) { setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1}) }
	for _, test := range []struct {
		name   string
		adjust func(f *managedFixture) func(*resource.ConfigRollout)
		after  func(t *testing.T, f *managedFixture, r *resource.ConfigRollout)
		want   resource.ConfigRolloutState
	}{
		{name: "the assignment changed", want: resource.RolloutAborted, after: func(t *testing.T, f *managedFixture, _ *resource.ConfigRollout) {
			if _, err := f.stores.DB.ExecContext(context.Background(), `UPDATE config_assignments SET resource_version=resource_version+1`); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "the actor lost permission", want: resource.RolloutPaused, after: func(t *testing.T, f *managedFixture, _ *resource.ConfigRollout) {
			demote(t, f, f.operator)
		}},
		{name: "the policy now requires approval", want: resource.RolloutPaused, after: func(_ *testing.T, f *managedFixture, _ *resource.ConfigRollout) {
			requireApproval(f)
		}},
		{name: "the approver lost permission", want: resource.RolloutPaused,
			adjust: func(f *managedFixture) func(*resource.ConfigRollout) { return approved(f.reader.UserID) },
			// The approver is a reader by the time the batch is due.
		},
		{name: "nobody approved in time", want: resource.RolloutAborted,
			adjust: func(*managedFixture) func(*resource.ConfigRollout) {
				return func(r *resource.ConfigRollout) {
					if err := r.RequireApproval(time.Now().Add(-time.Minute)); err != nil {
						panic(err)
					}
				}
			}},
		{name: "a Host moved into a protected environment", want: resource.RolloutPaused, after: func(t *testing.T, f *managedFixture, r *resource.ConfigRollout) {
			ctx := context.Background()
			prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod", Protected: true}
			if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
				t.Fatal(err)
			}
			host, err := f.stores.ResourceHosts.GetHost(ctx, f.owner.WorkspaceID, r.Hosts[0].Target.HostID)
			if err != nil {
				t.Fatal(err)
			}
			if err := f.stores.ResourceHosts.UpdateHostMetadata(ctx, resource.UpdateHostMetadataCommand{
				WorkspaceID:      f.owner.WorkspaceID,
				ID:               host.Metadata.ID,
				ExpectedRevision: host.Metadata.Revision,
				Name:             host.Metadata.Name,
				EnvironmentID:    prod.ID,
				Labels:           host.Metadata.Labels,
				Now:              time.Now(),
			}); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			f := newManagedFixture(t)
			var adjust func(*resource.ConfigRollout)
			if test.adjust != nil {
				adjust = test.adjust(f)
			}
			rollout := startRollout(t, f, 2, 2, 1, adjust)
			if test.after != nil {
				test.after(t, f, rollout)
			}
			got, _ := stepRollout(t, f, rollout.ID, time.Now())
			if got.State != test.want || got.Reason == "" || got.ReleasedBatch != 0 || len(queuedIDs(t, f)) != 0 {
				t.Fatalf("rollout = %+v, queued %v", got, queuedIDs(t, f))
			}
		})
	}

	// An approval that holds covers the batches: they are not held one by one.
	t.Run("an approved rollout releases", func(t *testing.T) {
		f := newManagedFixture(t)
		rollout := startRollout(t, f, 2, 2, 1, approved(f.owner.UserID))
		requireApproval(f)
		got, _ := stepRollout(t, f, rollout.ID, time.Now())
		if got.State != resource.RolloutRunning || got.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("rollout = %+v", got)
		}
	})
}

// A Host that is no longer as planned is sent nothing and counts as failed.
func TestConfigRolloutRefusesAChangedHost(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	rollout := startRollout(t, f, 3, 2, 2, func(r *resource.ConfigRollout) { r.Hosts[0].Target.HostGeneration++ })
	got, _ := stepRollout(t, f, rollout.ID, time.Now())
	if got.State != resource.RolloutRunning || got.Failures != 1 || got.Hosts[0].State != resource.RolloutHostFailed ||
		got.Hosts[0].ErrorClass != rolloutHostChanged || got.Hosts[0].OperationID != "" || got.Hosts[1].State != resource.RolloutHostReleased {
		t.Fatalf("rollout = %+v", got)
	}
	op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, got.Hosts[1].OperationID)
	if err != nil || len(op.Spec.Targets) != 1 || op.Spec.Targets[0].HostID != got.Hosts[1].Target.HostID {
		t.Fatalf("Operation = %+v, %v", op, err)
	}
}

// Refusals alone reach the threshold.
func TestConfigRolloutPausesOnRefusals(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	rollout := startRollout(t, f, 2, 1, 1, func(r *resource.ConfigRollout) { r.Hosts[0].Target.HostGeneration++ })
	got, _ := stepRollout(t, f, rollout.ID, time.Now())
	if got.State != resource.RolloutPaused || got.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
		t.Fatalf("rollout = %+v", got)
	}
}

// The canary has its own size and the later batches wait for all of it.
func TestConfigRolloutCanaryGoesFirst(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		settings := resource.ConfigRolloutSettings{BatchSize: 2, FailureThreshold: 4, CanarySize: 1}
		id := startRolloutWith(t, f, 4, settings, nil).ID
		now := time.Now()
		rollout, _ := stepRollout(t, f, id, now)
		batches := rollout.Batches()
		if rollout.CanarySize != 1 || len(batches) != 3 || batches[0].Hosts != 1 || batches[1].Hosts != 2 || batches[2].Hosts != 1 ||
			rollout.ReleasedBatch != 1 || rollout.Hosts[1].State != resource.RolloutHostPending {
			t.Fatalf("canary released = %+v", rollout)
		}
		if again, changed := stepRollout(t, f, id, now); changed || again.ReleasedBatch != 1 {
			t.Fatalf("step during the canary = %+v", again)
		}
		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutRunning || rollout.ReleasedBatch != 2 || rollout.Hosts[2].State != resource.RolloutHostReleased {
			t.Fatalf("after the canary = %+v", rollout)
		}
		// Later batches follow the threshold again.
		finishBatch(t, f, rollout, resource.TargetFailed)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutRunning || rollout.ReleasedBatch != 3 {
			t.Fatalf("failures after the canary = %+v", rollout)
		}
	})
}

// A failed canary Host ends the rollout below the threshold, also while paused.
func TestConfigRolloutFailedCanaryAborts(t *testing.T) {
	t.Parallel()
	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("paused=%t", paused), func(t *testing.T) {
			onEngines(t, func(t *testing.T, f *managedFixture) {
				settings := resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 3, CanarySize: 2}
				id := startRolloutWith(t, f, 3, settings, nil).ID
				now := time.Now()
				rollout, _ := stepRollout(t, f, id, now)
				if paused {
					if _, err := f.service.PauseConfigRollout(context.Background(), f.operator, id); err != nil {
						t.Fatal(err)
					}
				}
				finishBatch(t, f, rollout, resource.TargetFailed)
				rollout, _ = stepRollout(t, f, id, now)
				if rollout.State != resource.RolloutAborted || rollout.Reason != "2 canary Host(s) failed; plan again" ||
					rollout.ReleasedBatch != 1 || rollout.Hosts[2].State != resource.RolloutHostPending || len(queuedIDs(t, f)) != 0 ||
					len(auditActions(t, f, domain.AuditConfigAssignmentRolloutAborted)) != 1 || activeRollouts(t, f) != 0 {
					t.Fatalf("rollout = %+v", rollout)
				}
				if _, err := f.service.ResumeConfigRollout(context.Background(), f.operator, id); !errors.Is(err, resource.ErrConfigRolloutRefused) {
					t.Fatalf("resume = %v", err)
				}
			})
		})
	}
}

// A canary Host refused at release stops the whole canary before anything is sent.
func TestConfigRolloutRefusedCanaryHostSendsNothing(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	settings := resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 3, CanarySize: 2}
	rollout := startRolloutWith(t, f, 3, settings, func(r *resource.ConfigRollout) { r.Hosts[0].Target.HostGeneration++ })
	got, _ := stepRollout(t, f, rollout.ID, time.Now())
	if got.State != resource.RolloutAborted || got.ReleasedBatch != 0 || got.Hosts[0].ErrorClass != rolloutHostChanged ||
		got.Hosts[1].State != resource.RolloutHostPending || len(queuedIDs(t, f)) != 0 {
		t.Fatalf("rollout = %+v", got)
	}
}

// A canary leaves at least one Host for later.
func TestConfigRolloutCanarySizeBounds(t *testing.T) {
	t.Parallel()
	assignment := &resource.ConfigAssignment{}
	plan := &resource.ConfigPlan{}
	changes := map[resource.ID][]resource.ConfigRolloutItem{"a": nil, "b": nil, "c": nil}
	for _, size := range []int{-1, 3, 4} {
		_, err := resource.NewConfigRollout(assignment, plan, changes,
			resource.ConfigRolloutSettings{BatchSize: 1, CanarySize: size}, resource.ActorRef{}, nil, time.Now())
		if !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("canarySize %d = %v", size, err)
		}
	}
}
