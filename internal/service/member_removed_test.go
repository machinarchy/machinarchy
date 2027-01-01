package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ADR-139 §6: what a removed member left is cancelled with them.
func TestRemovingAMemberEndsWhatWaits(t *testing.T) {
	t.Parallel()
	onRequests(t, func(t *testing.T, f *requestFixture) {
		ctx := context.Background()
		request, other := f.ask(f.reader, f.productionHost), f.ask(f.operator, f.productionHost)
		token := storedToken(t, f.envFixture, f.operator, "ci", "")
		byToken, err := f.service.SubmitOperation(ctx, token, []resource.ID{f.productionHost}, TaskRequest{Task: run("uptime").Task, Concurrency: 1, AskApproval: true})
		if err != nil {
			t.Fatal(err)
		}
		approved := f.ask(f.reader, f.productionHost)
		if err := f.approve(approved.ID, "production"); err != nil {
			t.Fatal(err)
		}
		remove := func(who domain.Principal) {
			t.Helper()
			if err := f.stores.Users.RemoveWorkspaceMember(ctx, f.owner.WorkspaceID, who.UserID); err != nil {
				t.Fatal(err)
			}
		}
		cancelled := func(what string, id resource.ID) {
			t.Helper()
			op := f.get(f.owner, id)
			if op.Status.State != resource.OperationCancelled || op.FinishedAt == nil || op.Status.Targets[0].State != resource.TargetCancelled {
				t.Errorf("%s = %+v", what, op)
			}
			if err := f.approve(id, "production"); !errors.Is(err, resource.ErrNotPendingApproval) {
				t.Errorf("approve %s = %v", what, err)
			}
		}
		remove(f.reader)
		cancelled("the request", request.ID)
		for what, tc := range map[string]struct {
			id   resource.ID
			want resource.OperationState
		}{"another's run": {other.ID, resource.OperationPendingApproval}, "the run of another's token": {byToken.ID, resource.OperationPendingApproval},
			"what was approved before": {approved.ID, resource.OperationQueued}} {
			if got := f.state(tc.id); got != tc.want {
				t.Errorf("%s is %s, want %s", what, got, tc.want)
			}
		}
		// An operator's work that waits goes the same way: this is not about requests only.
		remove(f.operator)
		cancelled("an operator's run", other.ID)
		cancelled("the run of an operator's token", byToken.ID)
		ended := 0
		for _, event := range auditActions(t, f.managedFixture, domain.AuditOperationUpdated) {
			if event.Details["reason"] == domain.AuditReasonMemberRemoved {
				ended++
			}
		}
		if ended != 3 {
			t.Errorf("%d runs are recorded as ended with their author, want 3", ended)
		}
		if v, err := f.stores.Audit.VerifyAuditChain(ctx, f.owner.WorkspaceID); err != nil || !v.Valid {
			t.Errorf("audit chain = %+v, %v", v, err)
		}
		// The removed person asks for nothing with a session of before.
		if _, err := f.service.SubmitOperation(ctx, f.reader, []resource.ID{f.productionHost}, asked("uptime")); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("a removed member asks = %v", err)
		}
	})
}

func TestRolloutsAndWorkflowRunsOfARemovedMember(t *testing.T) {
	t.Parallel()
	remove := func(t *testing.T, f *managedFixture) {
		t.Helper()
		if err := f.stores.Users.RemoveWorkspaceMember(context.Background(), f.owner.WorkspaceID, f.operator.UserID); err != nil {
			t.Fatal(err)
		}
	}
	rollout := func(t *testing.T, f *managedFixture, id resource.ID) *resource.ConfigRollout {
		t.Helper()
		got, err := f.service.ConfigRolloutService.rollouts.GetConfigRollout(context.Background(), f.owner.WorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	workflow := func(t *testing.T, f *managedFixture, id resource.ID) *resource.WorkflowRun {
		t.Helper()
		got, err := f.service.WorkflowRunService.workflowRuns.GetWorkflowRun(context.Background(), f.owner.WorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	t.Run("rollout, first approval", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
			id := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID
			remove(t, f)
			if got := rollout(t, f, id); got.State != resource.RolloutAborted || got.Reason == "" {
				t.Errorf("rollout = %+v", got)
			}
			if events := auditActions(t, f, domain.AuditConfigAssignmentRolloutAborted); len(events) != 1 || events[0].Details["rollout_id"] != string(id) {
				t.Errorf("recorded %+v", events)
			}
			if err := heldRollout(f, id, resource.RolloutStageFirst).approve(f.owner); err == nil {
				t.Error("it was approved")
			}
		})
	})
	t.Run("rollout, second approval", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			now := time.Now()
			id := waitingForSecondApproval(t, f, now).ID
			remove(t, f)
			if got := rollout(t, f, id); got.State != resource.RolloutPendingApproval {
				t.Fatalf("rollout after its canary = %+v, hosts have changed already", got)
			}
			if err := heldRollout(f, id, resource.RolloutStageSecond).approve(f.owner); err != nil {
				t.Fatal(err)
			}
			if got, _ := stepRollout(t, f, id, now); got.State != resource.RolloutPaused || len(queuedIDs(t, f)) != 0 {
				t.Errorf("approved without its author = %+v", got)
			}
		})
	})
	t.Run("workflow run, first approval", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
			id := newRun(t, f, gatedSteps, 2, 2, 1).ID
			held := heldWorkflow(t, f, id, "")
			remove(t, f)
			if got := workflow(t, f, id); got.State != resource.WorkflowRunAborted || got.Reason == "" {
				t.Errorf("workflow run = %+v", got)
			}
			if events := auditActions(t, f, domain.AuditWorkflowRunAborted); len(events) != 1 || events[0].Details["run_id"] != string(id) {
				t.Errorf("recorded %+v", events)
			}
			if err := held.approve(f.owner); err == nil {
				t.Error("it was approved")
			}
			var claims int
			if err := f.stores.DB.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM workflow_run_claims`).Scan(&claims); err != nil || claims != 0 {
				t.Errorf("%d hosts are still claimed, %v", claims, err)
			}
		})
	})
	t.Run("workflow run, in a step", func(t *testing.T) {
		t.Parallel()
		onEngines(t, func(t *testing.T, f *managedFixture) {
			id := newRun(t, f, gatedSteps, 2, 2, 1).ID
			settle(t, f, id, time.Now())
			finishStep(t, f)
			settle(t, f, id, time.Now())
			heldWorkflow(t, f, id, "confirm")
			remove(t, f)
			if got := workflow(t, f, id); got.State != resource.WorkflowRunPendingApproval {
				t.Errorf("a workflow run that has done something = %+v", got)
			}
		})
	})
}
