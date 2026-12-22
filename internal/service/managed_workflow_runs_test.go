package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const twoSteps = `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: stop, kind: run, argv: [echo, stop], timeoutSeconds: 60}
  - steps:
      - {id: start, kind: run, argv: [echo, start], timeoutSeconds: 60}
`

const gatedSteps = `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: stop, kind: run, argv: [echo, stop], timeoutSeconds: 60}
      - {id: confirm, kind: approval}
      - {id: start, kind: run, argv: [echo, start], timeoutSeconds: 60}
`

// newRun stores a workflow and starts a run of it on n new Hosts, as the
// operator.
func newRun(t *testing.T, f *managedFixture, document string, n, batch, threshold int) *resource.WorkflowRun {
	t.Helper()
	ctx := context.Background()
	setDependency(t, f.service, "identities", f.stores.Access)
	ids := approvalHosts(t, f, n)
	if _, err := f.service.CreateWorkflow(ctx, f.operator, "maintain", []byte(document)); err != nil {
		t.Fatal(err)
	}
	run, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain",
		resource.WorkflowRunSettings{HostIDs: ids, BatchSize: batch, FailureThreshold: threshold})
	if err != nil {
		t.Fatal(err)
	}
	return run
}

// stepRun advances the run once and returns it as stored.
func stepRun(t *testing.T, f *managedFixture, id resource.ID, now time.Time) (*resource.WorkflowRun, bool) {
	t.Helper()
	_, changed, err := f.service.StepWorkflowRun(context.Background(), f.owner.WorkspaceID, id, now)
	if err != nil {
		t.Fatal(err)
	}
	run, err := f.service.WorkflowRunService.workflowRuns.GetWorkflowRun(context.Background(), f.owner.WorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	return run, changed
}

// settle steps the run until nothing changes.
func settle(t *testing.T, f *managedFixture, id resource.ID, now time.Time) *resource.WorkflowRun {
	t.Helper()
	for range 20 {
		if run, changed := stepRun(t, f, id, now); !changed {
			return run
		}
	}
	t.Fatal("the run keeps changing")
	return nil
}

// finishStep ends the one queued Operation, failing the Hosts in failed, and
// returns it.
func finishStep(t *testing.T, f *managedFixture, failed ...resource.ID) *resource.Operation {
	t.Helper()
	queued := queuedIDs(t, f)
	if len(queued) != 1 {
		t.Fatalf("queued = %v, want one step", queued)
	}
	var id resource.ID
	for key := range queued {
		id = key
	}
	op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	finishObserve(t, f, id, func(host resource.ID) (resource.TargetState, resource.TargetResult) {
		for _, bad := range failed {
			if host == bad {
				return resource.TargetFailed, resource.TargetResult{ErrorClass: resource.ErrorClassItemsFailed}
			}
		}
		return resource.TargetSucceeded, resource.TargetResult{}
	})
	return op
}

func TestWorkflowRunTakesBatchesThroughStepsInOrder(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		id := newRun(t, f, twoSteps, 3, 2, 1).ID
		for _, want := range []struct {
			argument string
			hosts    int
		}{{"stop", 2}, {"start", 2}, {"stop", 1}, {"start", 1}} {
			settle(t, f, id, now)
			op := finishStep(t, f)
			if got := op.Spec.Task.Argv(); len(got) != 2 || got[1] != want.argument || len(op.Spec.Targets) != want.hosts ||
				op.OwnerKind != resource.WorkflowRunOwnerKind || op.OwnerID != id || op.CreatedBy.UserID != f.operator.UserID {
				t.Fatalf("step %s = %+v", want.argument, op)
			}
		}
		run := settle(t, f, id, now)
		if run.State != resource.WorkflowRunCompleted || run.TotalFailures != 0 || len(run.Results) != 6 ||
			run.Hosts[2].State != resource.WorkflowHostSucceeded || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("run = %+v", run)
		}
		for action, want := range map[string]int{domain.AuditWorkflowRunCreated: 1, domain.AuditWorkflowRunBatchStarted: 2, domain.AuditWorkflowRunCompleted: 1} {
			if events := auditActions(t, f, action); len(events) != want {
				t.Errorf("%s events = %d, want %d", action, len(events), want)
			}
		}
		keys, err := f.service.WorkflowRunService.workflowRuns.ListActiveWorkflowRunKeys(context.Background(), resource.WorkflowRunKey{}, 10)
		if err != nil || len(keys) != 0 {
			t.Fatalf("active = %v, %v", keys, err)
		}
	})
}

// A failed step stops the run: no later step or batch is sent.
func TestWorkflowRunFailedStepSendsNothingFurther(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		started := newRun(t, f, twoSteps, 3, 2, 1)
		id := started.ID
		settle(t, f, id, now)
		finishStep(t, f, started.Hosts[0].Target.HostID)
		run := settle(t, f, id, now)
		if run.State != resource.WorkflowRunPaused || run.Reason == "" || run.Batch != 1 ||
			run.Hosts[0].State != resource.WorkflowHostFailed || run.Hosts[0].ErrorClass != string(resource.ErrorClassItemsFailed) ||
			run.Hosts[2].State != resource.WorkflowHostPending || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after the failure = %+v", run)
		}
		if later := settle(t, f, id, now.Add(time.Hour)); later.State != resource.WorkflowRunPaused || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("a paused run moved = %+v", later)
		}

		// Resumed, it goes on without the failed Host and repeats no step.
		if _, err := f.service.ResumeWorkflowRun(ctx, f.operator, id); err != nil {
			t.Fatal(err)
		}
		settle(t, f, id, now)
		op := finishStep(t, f)
		if op.Spec.Task.Argv()[1] != "start" || len(op.Spec.Targets) != 1 || op.Spec.Targets[0].HostID != started.Hosts[1].Target.HostID {
			t.Fatalf("after resume = %+v", op.Spec)
		}
	})
}

func TestWorkflowRunTimedOutStepStopsAndCancels(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		id := newRun(t, f, twoSteps, 3, 2, 1).ID
		run := settle(t, f, id, now)
		due := now.Add(time.Minute + resource.WorkflowStepGrace)
		if len(run.Results) != 2 || run.Results[0].DueAt.Sub(due).Abs() > time.Millisecond {
			t.Fatalf("started = %+v", run.Results)
		}
		if _, changed := stepRun(t, f, id, due.Add(-time.Second)); changed {
			t.Fatal("timed out early")
		}
		run = settle(t, f, id, due.Add(time.Second))
		if run.State != resource.WorkflowRunPaused || run.TotalFailures != 2 || run.Results[0].ErrorClass != workflowTimedOut ||
			len(run.Results) != 2 || run.Hosts[2].State != resource.WorkflowHostPending {
			t.Fatalf("overdue = %+v", run)
		}
		op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, run.Results[0].OperationID)
		if err != nil || !op.Status.CancelAsked && !op.IsTerminal() {
			t.Fatalf("the overdue Operation = %+v, %v", op, err)
		}
	})
}

func TestWorkflowRunApprovalStep(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		id := newRun(t, f, gatedSteps, 2, 1, 1).ID
		settle(t, f, id, now)
		finishStep(t, f)
		run := settle(t, f, id, now)
		if run.State != resource.WorkflowRunPendingApproval || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("at the approval step = %+v", run)
		}
		self := f.owner
		self.UserID = f.operator.UserID
		if _, err := f.service.ApproveWorkflowRun(ctx, self, id, "confirm"); !errors.Is(err, resource.ErrSelfApproval) {
			t.Fatalf("self approval = %v", err)
		}
		if _, err := f.service.ApproveWorkflowRun(ctx, f.operator, id, "confirm"); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("an operator approved = %v", err)
		}
		if _, err := f.service.ApproveWorkflowRun(ctx, f.owner, id, ""); !errors.Is(err, resource.ErrWorkflowRunRefused) {
			t.Fatalf("approval of something else = %v", err)
		}
		if _, err := f.service.ApproveWorkflowRun(ctx, f.owner, id, "confirm"); err != nil {
			t.Fatal(err)
		}
		// The second batch passes the approval step without asking again.
		for range 3 {
			settle(t, f, id, now)
			finishStep(t, f)
		}
		if run := settle(t, f, id, now); run.State != resource.WorkflowRunCompleted || len(run.StepApprovals) != 1 {
			t.Fatalf("run = %+v", run)
		}
	})
}

func TestWorkflowRunApprovalBeforeTheFirstStep(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
		// Batches of one do not avoid a policy that counts the whole run.
		run := newRun(t, f, twoSteps, 2, 1, 1)
		if run.State != resource.WorkflowRunPendingApproval {
			t.Fatalf("run = %+v", run)
		}
		if waiting := settle(t, f, run.ID, now); waiting.Batch != 0 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("unapproved = %+v", waiting)
		}
		if _, err := f.service.RejectWorkflowRun(ctx, f.owner, run.ID, ""); err != nil {
			t.Fatal(err)
		}
		if ended := settle(t, f, run.ID, now); ended.State != resource.WorkflowRunAborted || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("rejected = %+v", ended)
		}
		if events := auditActions(t, f, domain.AuditWorkflowRunRejected); len(events) != 1 {
			t.Errorf("rejected events = %d", len(events))
		}
	})
}

func TestWorkflowRunRefusals(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		first := newRun(t, f, twoSteps, 2, 2, 1)
		settings := resource.WorkflowRunSettings{HostIDs: []resource.ID{first.Hosts[0].Target.HostID}, BatchSize: 1}
		if _, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings); !errors.Is(err, resource.ErrWorkflowHostBusy) {
			t.Fatalf("a busy Host = %v", err)
		}
		if _, err := f.service.StartWorkflowRun(ctx, f.reader, "maintain", settings); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("a reader started a run = %v", err)
		}
		if _, err := f.service.AbortWorkflowRun(ctx, f.reader, first.ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("a reader aborted = %v", err)
		}
		for name, steps := range map[string]string{
			"twice":    "      - {id: a, kind: apply, assignment: web}\n      - {id: b, kind: apply, assignment: web}\n",
			"no-group": "      - {id: a, kind: run, argv: [echo], timeoutSeconds: 60, when: {hostMatches: {groups: [absent]}}}\n",
		} {
			document := "apiVersion: machinarchy.io/workflow/v1\nstages:\n  - steps:\n" + steps
			if _, err := f.service.CreateWorkflow(ctx, f.operator, name, []byte(document)); err != nil {
				t.Fatal(err)
			}
			if _, err := f.service.StartWorkflowRun(ctx, f.operator, name, settings); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("a run of %s = %v", name, err)
			}
		}

		// A stale write loses, so a second replica cannot start a step again.
		stale := *first
		settle(t, f, first.ID, now)
		if err := f.service.WorkflowRunService.workflowRuns.CommitWorkflowRun(ctx, &stale, nil); !errors.Is(err, resource.ErrConflict) {
			t.Fatalf("stale write = %v", err)
		}

		// An ended run frees its Hosts.
		if _, err := f.service.AbortWorkflowRun(ctx, f.operator, first.ID); err != nil {
			t.Fatal(err)
		}
		finishStep(t, f)
		if ended := settle(t, f, first.ID, now); ended.Unreported() || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after abort = %+v", ended)
		}
		settings.HostIDs = []resource.ID{first.Hosts[0].Target.HostID, first.Hosts[1].Target.HostID}
		second, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if err != nil {
			t.Fatal(err)
		}

		// A command no longer allowed is not sent.
		f.execution.Store(&domain.ExecutionPolicy{})
		if run := settle(t, f, second.ID, now); run.State != resource.WorkflowRunPaused ||
			run.Hosts[0].ErrorClass != workflowExecutionRefused || run.Hosts[1].State != resource.WorkflowHostPending || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("with execution off = %+v", run)
		}
	})
}

// A Host that an enforce assignment could change is sent nothing (ADR-088 §4).
func TestWorkflowRunSkipsEnforcedHosts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		run := newRun(t, f, twoSteps, 2, 1, 1)
		enforcing(t, f, "motd")
		got := settle(t, f, run.ID, time.Now())
		if got.State != resource.WorkflowRunPaused ||
			got.Hosts[0].ErrorClass != workflowEnforced || len(got.Results) != 0 {
			t.Fatalf("enforced = %+v", got)
		}
	})
}
