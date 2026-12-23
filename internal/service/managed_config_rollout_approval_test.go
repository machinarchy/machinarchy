package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// canaryDone requests a rollout of three Hosts that needs approval, with a
// canary of one, approves the canary and lets it succeed.
func canaryDone(t *testing.T, f *managedFixture, settings resource.ConfigRolloutSettings, now time.Time) *resource.ConfigRollout {
	t.Helper()
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
	settings.CanarySize, settings.BatchSize = 1, 2
	id := requestRollout(t, f, 3, settings).RolloutID
	view, err := f.service.ApproveConfigRollout(context.Background(), f.owner, id, resource.RolloutStageFirst)
	if err != nil || !view.TwoStages || view.State != resource.RolloutRunning || view.SecondApproval != nil {
		t.Fatalf("canary approved = %+v, %v", view, err)
	}
	rollout, _ := stepRollout(t, f, id, now)
	if rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 1 {
		t.Fatalf("canary released = %+v", rollout)
	}
	finishBatch(t, f, rollout, resource.TargetSucceeded)
	return rollout
}

// waitingForSecondApproval also steps once, so that the rollout asks.
func waitingForSecondApproval(t *testing.T, f *managedFixture, now time.Time) *resource.ConfigRollout {
	t.Helper()
	rollout := canaryDone(t, f, resource.ConfigRolloutSettings{}, now)
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	if rollout.State != resource.RolloutPendingApproval || rollout.SecondApproval == nil || rollout.Reason == "" ||
		rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
		t.Fatalf("after the canary = %+v", rollout)
	}
	return rollout
}

// An unapproved second stage sends nothing (ADR-087).
func TestConfigRolloutSecondApproval(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		rollout := waitingForSecondApproval(t, f, now)
		id := rollout.ID
		if again, changed := stepRollout(t, f, id, now.Add(time.Minute)); changed || again.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("while waiting = %+v", again)
		}
		// A decision meant for the canary does not cover the other Hosts.
		if _, err := f.service.ApproveConfigRollout(ctx, f.owner, id, resource.RolloutStageFirst); !errors.Is(err, resource.ErrConfigRolloutRefused) {
			t.Fatalf("stage 1 again = %v", err)
		}
		self := f.owner
		self.UserID = f.operator.UserID
		if _, err := f.service.ApproveConfigRollout(ctx, self, id, resource.RolloutStageSecond); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("self approval = %v", err)
		}
		if _, err := f.service.ApproveConfigRollout(ctx, f.operator, id, resource.RolloutStageSecond); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("an operator approved = %v", err)
		}
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); !errors.Is(err, resource.ErrConfigRolloutRefused) {
			t.Fatalf("resume while waiting = %v", err)
		}
		// Nor does the store release without the approval.
		forced := *rollout
		forced.State = resource.RolloutRunning
		if err := f.service.ConfigRolloutService.rollouts.CommitConfigRollout(ctx, &forced, 0, nil); err != nil {
			t.Fatal(err)
		}
		forced.ReleasedBatch = 2
		if err := f.service.ConfigRolloutService.rollouts.CommitConfigRollout(ctx, &forced, 1, nil); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("forced release = %v", err)
		}
		forced.State, forced.ReleasedBatch = resource.RolloutPendingApproval, 1
		if err := f.service.ConfigRolloutService.rollouts.CommitConfigRollout(ctx, &forced, 0, nil); err != nil {
			t.Fatal(err)
		}

		view, err := f.service.ApproveConfigRollout(ctx, f.owner, id, resource.RolloutStageSecond)
		if err != nil || view.State != resource.RolloutRunning || view.Reason != "" ||
			view.Approval.Decision != resource.ApprovalApproved || view.SecondApproval.DecidedByUserID != f.owner.UserID {
			t.Fatalf("approved = %+v, %v", view, err)
		}
		if rollout, _ = stepRollout(t, f, id, now); rollout.ReleasedBatch != 2 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("second batch = %+v", rollout)
		}
		requested := auditActions(t, f, domain.AuditConfigAssignmentRolloutApprovalRequested)
		if len(requested) == 0 || requested[0].Details["stage"] != "2" {
			t.Errorf("requests = %+v", requested)
		}
		stages := map[string]bool{}
		for _, event := range auditActions(t, f, domain.AuditConfigAssignmentRolloutApproved) {
			stages[event.Details["stage"]] = true
		}
		if !stages["1"] || !stages["2"] {
			t.Errorf("approved stages = %v", stages)
		}
	})
}

// The second approval is asked only once the canary's gate has passed.
func TestConfigRolloutSecondApprovalFollowsTheGate(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	now := time.Now()
	delay := 0
	rollout := canaryDone(t, f, resource.ConfigRolloutSettings{HealthGate: &resource.ConfigRolloutHealthGate{DelaySeconds: &delay}}, now)
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	gate := rollout.Gate(1)
	if rollout.SecondApproval != nil || gate == nil || gate.State != resource.RolloutGateChecking {
		t.Fatalf("checking = %+v", rollout)
	}
	finishObserve(t, f, gate.OperationIDs[0], answerWith(compliant("motd")))
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	if rollout.SecondApproval != nil || rollout.Gate(1).State != resource.RolloutGatePassed {
		t.Fatalf("passed = %+v", rollout)
	}
	rollout, _ = stepRollout(t, f, rollout.ID, now)
	if rollout.State != resource.RolloutPendingApproval || rollout.SecondApproval == nil || rollout.ReleasedBatch != 1 {
		t.Fatalf("after the gate = %+v", rollout)
	}
}

func TestConfigRolloutSecondApprovalRefused(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	untouched := func(t *testing.T, f *managedFixture, r *resource.ConfigRollout) {
		t.Helper()
		if r.ReleasedBatch != 1 || r.Hosts[1].State != resource.RolloutHostPending || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("the other Hosts were touched: %+v", r)
		}
	}

	t.Run("rejected", func(t *testing.T) {
		f := newManagedFixture(t)
		id := waitingForSecondApproval(t, f, time.Now()).ID
		view, err := f.service.RejectConfigRollout(ctx, f.owner, id, resource.RolloutStageSecond)
		if err != nil || view.State != resource.RolloutAborted || view.Approval.Decision != resource.ApprovalApproved ||
			view.SecondApproval.Decision != resource.ApprovalRejected {
			t.Fatalf("rejected = %+v, %v", view, err)
		}
		rollout, _ := stepRollout(t, f, id, time.Now())
		untouched(t, f, rollout)
		if events := auditActions(t, f, domain.AuditConfigAssignmentRolloutRejected); len(events) != 1 || events[0].Details["stage"] != "2" {
			t.Errorf("rejections = %+v", events)
		}
	})

	t.Run("not in time", func(t *testing.T) {
		f := newManagedFixture(t)
		waiting := waitingForSecondApproval(t, f, time.Now())
		rollout, _ := stepRollout(t, f, waiting.ID, waiting.SecondApproval.ExpiresAt)
		if rollout.State != resource.RolloutAborted {
			t.Fatalf("expired = %+v", rollout)
		}
		untouched(t, f, rollout)
	})

	t.Run("not by whoever last resumed", func(t *testing.T) {
		f := newManagedFixture(t)
		now := time.Now()
		id := canaryDone(t, f, resource.ConfigRolloutSettings{}, now).ID
		if _, err := f.service.PauseConfigRollout(ctx, f.operator, id); err != nil {
			t.Fatal(err)
		}
		resumed, err := f.service.ResumeConfigRollout(ctx, f.owner, id)
		if err != nil || resumed.SecondApproval != nil {
			t.Fatalf("resumed = %+v, %v", resumed, err)
		}
		rollout, _ := stepRollout(t, f, id, now)
		untouched(t, f, rollout)
		if _, err := f.service.ApproveConfigRollout(ctx, f.owner, id, resource.RolloutStageSecond); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("approval by the resumer = %v", err)
		}
	})

	t.Run("the approver can no longer approve", func(t *testing.T) {
		f := newManagedFixture(t)
		id := waitingForSecondApproval(t, f, time.Now()).ID
		gone := f.owner
		gone.UserID = 9999
		if _, err := f.service.ApproveConfigRollout(ctx, gone, id, resource.RolloutStageSecond); err != nil {
			t.Fatal(err)
		}
		rollout, _ := stepRollout(t, f, id, time.Now())
		if rollout.State != resource.RolloutPaused {
			t.Fatalf("rollout = %+v", rollout)
		}
		untouched(t, f, rollout)
	})
}

// Without a canary one approval still covers the rollout.
func TestConfigRolloutWithoutACanaryHasOneStage(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
	id := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID
	view, err := f.service.ApproveConfigRollout(context.Background(), f.owner, id, resource.RolloutStageFirst)
	if err != nil || view.TwoStages {
		t.Fatalf("approved = %+v, %v", view, err)
	}
	now := time.Now()
	rollout, _ := stepRollout(t, f, id, now)
	finishBatch(t, f, rollout, resource.TargetSucceeded)
	if rollout, _ = stepRollout(t, f, id, now); rollout.ReleasedBatch != 2 || rollout.SecondApproval != nil {
		t.Fatalf("second batch = %+v", rollout)
	}
}
