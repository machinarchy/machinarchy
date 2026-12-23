package service

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const parallelSteps = `apiVersion: machinarchy.io/workflow/v1
stages:
  - parallel: true
    steps:
      - {id: left, kind: run, argv: [echo, left], timeoutSeconds: 60}
      - {id: right, kind: run, argv: [echo, right], timeoutSeconds: 60}
  - steps:
      - {id: after, kind: run, argv: [echo, after], timeoutSeconds: 60}
`

// queuedSteps returns the queued Operations by the last argument of their command.
func queuedSteps(t *testing.T, f *managedFixture) map[string]*resource.Operation {
	t.Helper()
	steps := map[string]*resource.Operation{}
	for id := range queuedIDs(t, f) {
		op, err := f.stores.Operations.GetOperation(context.Background(), f.owner.WorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		argv := op.Spec.Task.Argv()
		steps[argv[len(argv)-1]] = op
	}
	return steps
}

// finishOperation ends one Operation, failing the Hosts in failed.
func finishOperation(t *testing.T, f *managedFixture, op *resource.Operation, failed ...resource.ID) {
	t.Helper()
	finishObserve(t, f, op.ID, func(host resource.ID) (resource.TargetState, resource.TargetResult) {
		if slices.Contains(failed, host) {
			return resource.TargetFailed, resource.TargetResult{ErrorClass: resource.ErrorClassItemsFailed}
		}
		return resource.TargetSucceeded, resource.TargetResult{}
	})
}

func TestWorkflowRunParallelStageWaitsForEveryStep(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		started := newRun(t, f, parallelSteps, 2, 2, 2)
		settle(t, f, started.ID, now)
		stage := queuedSteps(t, f)
		if len(stage) != 2 || stage["left"] == nil || stage["right"] == nil ||
			len(stage["left"].Spec.Targets) != 2 || len(stage["right"].Spec.Targets) != 2 {
			t.Fatalf("the stage started = %v", stage)
		}

		// One step ended, with a failure: the stage goes on and nothing follows.
		finishOperation(t, f, stage["left"], started.Hosts[0].Target.HostID)
		run := settle(t, f, started.ID, now)
		if queued := queuedSteps(t, f); len(queued) != 1 || queued["right"] == nil || run.Step != 0 || !run.Unreported() {
			t.Fatalf("with one step open = %+v, queued %v", run, queued)
		}

		// The Host that failed takes no later step.
		finishOperation(t, f, stage["right"])
		settle(t, f, started.ID, now)
		next := queuedSteps(t, f)
		if len(next) != 1 || next["after"] == nil || len(next["after"].Spec.Targets) != 1 ||
			next["after"].Spec.Targets[0].HostID != started.Hosts[1].Target.HostID {
			t.Fatalf("after the stage = %v", next)
		}
		finishOperation(t, f, next["after"])
		if run := settle(t, f, started.ID, now); run.State != resource.WorkflowRunCompleted || run.TotalFailures != 1 || len(run.Results) != 5 {
			t.Fatalf("run = %+v", run)
		}
	})
}

// A false condition skips its step for that Host, records why, and is no failure.
func TestWorkflowRunConditionSkipsAStep(t *testing.T) {
	t.Parallel()
	const document = `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: only-a, kind: run, argv: [echo, only-a], timeoutSeconds: 60, when: {hostMatches: {include: [web-a]}}}
  - steps:
      - {id: nobody, kind: run, argv: [echo, nobody], timeoutSeconds: 60, when: {hostMatches: {include: [absent]}}}
  - steps:
      - {id: all, kind: run, argv: [echo, all], timeoutSeconds: 60}
`
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		started := newRun(t, f, document, 2, 2, 1)
		first, second := started.Hosts[0].Target.HostID, started.Hosts[1].Target.HostID
		settle(t, f, started.ID, now)
		op := finishStep(t, f)
		if len(op.Spec.Targets) != 1 || op.Spec.Targets[0].HostID != first {
			t.Fatalf("conditional step = %+v", op.Spec.Targets)
		}
		// A step no Host takes is passed without an Operation.
		settle(t, f, started.ID, now)
		if op := finishStep(t, f); op.Spec.Task.Argv()[1] != "all" || len(op.Spec.Targets) != 2 {
			t.Fatalf("last step = %+v", op.Spec)
		}
		run := settle(t, f, started.ID, now)
		if run.State != resource.WorkflowRunCompleted || run.TotalFailures != 0 || len(run.Results) != 6 {
			t.Fatalf("run = %+v", run)
		}
		skipped := map[string][]resource.ID{}
		for _, result := range run.Results {
			if result.State != resource.WorkflowStepSkipped {
				continue
			}
			if result.ErrorClass != resource.WorkflowSkipConditionFalse || result.OperationID != "" || result.FinishedAt == nil {
				t.Fatalf("skip = %+v", result)
			}
			skipped[result.StepID] = append(skipped[result.StepID], result.HostID)
		}
		if len(skipped) != 2 || !slices.Equal(skipped["only-a"], []resource.ID{second}) || len(skipped["nobody"]) != 2 {
			t.Fatalf("skipped = %v", skipped)
		}
	})
}

// An approval in a parallel stage holds all of it.
func TestWorkflowRunApprovalHoldsItsParallelStage(t *testing.T) {
	t.Parallel()
	const document = `apiVersion: machinarchy.io/workflow/v1
stages:
  - parallel: true
    steps:
      - {id: left, kind: run, argv: [echo, left], timeoutSeconds: 60}
      - {id: confirm, kind: approval}
      - {id: right, kind: run, argv: [echo, right], timeoutSeconds: 60}
`
	onEngines(t, func(t *testing.T, f *managedFixture) {
		now := time.Now()
		id := newRun(t, f, document, 1, 1, 1).ID
		if run := settle(t, f, id, now); run.State != resource.WorkflowRunPendingApproval || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("unapproved = %+v", run)
		}
		if _, err := f.service.ApproveWorkflowRun(context.Background(), f.owner, id, "confirm"); err != nil {
			t.Fatal(err)
		}
		settle(t, f, id, now)
		stage := queuedSteps(t, f)
		if len(stage) != 2 {
			t.Fatalf("approved = %v", stage)
		}
		for _, op := range stage {
			finishOperation(t, f, op)
		}
		if run := settle(t, f, id, now); run.State != resource.WorkflowRunCompleted {
			t.Fatalf("run = %+v", run)
		}
	})
}
