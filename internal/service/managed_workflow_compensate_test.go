package service

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// compensated is three steps, the last of which says what its failure does.
func compensated(onFailure string) string {
	return `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - id: drain
        kind: run
        argv: [echo, drain]
        timeoutSeconds: 60
        compensate:
          - {id: undrain, kind: run, argv: [echo, undrain], timeoutSeconds: 60}
          - {id: verify, kind: run, argv: [echo, verify], timeoutSeconds: 60}
      - id: stop
        kind: run
        argv: [echo, stop]
        timeoutSeconds: 60
        compensate:
          - {id: start, kind: run, argv: [echo, start], timeoutSeconds: 60}
      - {id: deploy, kind: run, argv: [echo, deploy], timeoutSeconds: 60, onFailure: ` + onFailure + `}
      - {id: after, kind: run, argv: [echo, after], timeoutSeconds: 60}
`
}

// sent ends the one queued step, which must be the named one on the hosts,
// failing those in failed, and settles the run.
func sent(t *testing.T, f *managedFixture, id resource.ID, name string, hosts []resource.ID, failed ...resource.ID) *resource.WorkflowRun {
	t.Helper()
	op := finishStep(t, f, failed...)
	argv := op.Spec.Task.Argv()
	var targets []resource.ID
	for _, target := range op.Spec.Targets {
		targets = append(targets, target.HostID)
	}
	slices.Sort(targets)
	want := slices.Sorted(slices.Values(hosts))
	if argv[len(argv)-1] != name || !slices.Equal(targets, want) {
		t.Fatalf("sent %v to %v, want %s to %v", argv, targets, name, want)
	}
	return settle(t, f, id, time.Now())
}

// A failed step that says compensate undoes the steps that succeeded, last
// first, and then the Host stops.
func TestWorkflowRunFailedStepCompensates(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("compensate"), 2, 2, 1)
		id := started.ID
		bad, good := started.Hosts[0].Target.HostID, started.Hosts[1].Target.HostID
		both, one := []resource.ID{bad, good}, []resource.ID{bad}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", both)
		sent(t, f, id, "stop", both)
		// The threshold is reached, but the Host compensates first.
		if run := sent(t, f, id, "deploy", both, bad); run.State != resource.WorkflowRunRunning {
			t.Fatalf("before compensation = %+v", run)
		}
		sent(t, f, id, "start", one)
		sent(t, f, id, "undrain", one)
		run := sent(t, f, id, "verify", one)
		if run.State != resource.WorkflowRunPaused || run.TotalFailures != 1 || run.Hosts[0].State != resource.WorkflowHostFailed ||
			run.Hosts[0].ErrorClass != string(resource.ErrorClassItemsFailed) || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after compensation = %+v", run)
		}
		if events := auditActions(t, f, domain.AuditWorkflowRunCompensationStarted); len(events) != 3 {
			t.Errorf("compensation events = %d, want 3", len(events))
		}
		if _, err := f.service.ResumeWorkflowRun(context.Background(), f.operator, id); err != nil {
			t.Fatal(err)
		}
		settle(t, f, id, time.Now())
		if run := sent(t, f, id, "after", []resource.ID{good}); run.State != resource.WorkflowRunCompleted {
			t.Fatalf("run = %+v", run)
		}
	})
}

// onFailure: stop, the default, sends nothing more to the Host.
func TestWorkflowRunFailedStepStopsWithoutCompensating(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("stop"), 1, 1, 1)
		id, host := started.ID, []resource.ID{started.Hosts[0].Target.HostID}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", host)
		sent(t, f, id, "stop", host)
		// No Host is left, so the run completes.
		if run := sent(t, f, id, "deploy", host, host[0]); run.State != resource.WorkflowRunCompleted || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("run = %+v", run)
		}
	})
}

// A failed compensation pauses the run below its threshold, and the Host takes
// no further compensation, also after a resume.
func TestWorkflowRunFailedCompensationPauses(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("compensate"), 2, 1, 2)
		id := started.ID
		first, second := []resource.ID{started.Hosts[0].Target.HostID}, []resource.ID{started.Hosts[1].Target.HostID}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", first)
		sent(t, f, id, "stop", first)
		sent(t, f, id, "deploy", first, first[0])
		run := sent(t, f, id, "start", first, first[0])
		if run.State != resource.WorkflowRunPaused || run.Reason != resource.WorkflowCompensationFailed ||
			run.TotalFailures != 1 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after the failed compensation = %+v", run)
		}
		if _, err := f.service.ResumeWorkflowRun(context.Background(), f.operator, id); err != nil {
			t.Fatal(err)
		}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", second)
	})
}

// A compensation that never answers fails like any step.
func TestWorkflowRunTimedOutCompensationPauses(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("compensate"), 1, 1, 1)
		id, host := started.ID, []resource.ID{started.Hosts[0].Target.HostID}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", host)
		sent(t, f, id, "stop", host)
		sent(t, f, id, "deploy", host, host[0])
		run := settle(t, f, id, time.Now().Add(time.Hour))
		if run.State != resource.WorkflowRunPaused || run.Reason != resource.WorkflowCompensationFailed {
			t.Fatalf("run = %+v", run)
		}
	})
}

// An aborted run sends no compensation.
func TestWorkflowRunAbortSendsNoCompensation(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("compensate"), 1, 1, 1)
		id, host := started.ID, []resource.ID{started.Hosts[0].Target.HostID}
		settle(t, f, id, time.Now())
		sent(t, f, id, "drain", host)
		op := queuedSteps(t, f)["stop"]
		finishOperation(t, f, op)
		settle(t, f, id, time.Now())
		deploy := queuedSteps(t, f)["deploy"]
		if _, err := f.service.AbortWorkflowRun(context.Background(), f.operator, id); err != nil {
			t.Fatal(err)
		}
		finishOperation(t, f, deploy, host[0])
		if run := settle(t, f, id, time.Now()); run.State != resource.WorkflowRunAborted || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("run = %+v", run)
		}
	})
}

// A step the execution policy refuses counts as failed, and its compensation is
// checked against the policy too.
func TestWorkflowRunRefusedCompensationIsNotSent(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, compensated("compensate"), 1, 1, 1)
		id, host := started.ID, []resource.ID{started.Hosts[0].Target.HostID}
		settle(t, f, id, time.Now())
		op := finishStep(t, f)
		settle(t, f, id, time.Now())
		finishStep(t, f)
		if op.Spec.Targets[0].HostID != host[0] {
			t.Fatalf("drain = %+v", op.Spec)
		}
		f.execution.Store(&domain.ExecutionPolicy{})
		run := settle(t, f, id, time.Now())
		var classes []string
		for _, result := range run.Results {
			if result.State == resource.WorkflowStepFailed {
				classes = append(classes, result.StepID+":"+result.ErrorClass)
			}
		}
		slices.Sort(classes)
		if run.State != resource.WorkflowRunPaused || run.Reason != resource.WorkflowCompensationFailed || len(queuedIDs(t, f)) != 0 ||
			strings.Join(classes, ",") != "deploy:"+workflowExecutionRefused+",start:"+workflowExecutionRefused {
			t.Fatalf("run = %+v, failed %v", run, classes)
		}
	})
}

// A failure in a parallel stage compensates after the stage ended, including the
// steps of the stage that succeeded.
func TestWorkflowRunCompensatesAfterAParallelStage(t *testing.T) {
	t.Parallel()
	const document = `apiVersion: machinarchy.io/workflow/v1
stages:
  - parallel: true
    steps:
      - {id: left, kind: run, argv: [echo, left], timeoutSeconds: 60, onFailure: compensate}
      - id: right
        kind: run
        argv: [echo, right]
        timeoutSeconds: 60
        compensate:
          - {id: undo, kind: run, argv: [echo, undo], timeoutSeconds: 60}
`
	onEngines(t, func(t *testing.T, f *managedFixture) {
		started := newRun(t, f, document, 1, 1, 1)
		id, host := started.ID, started.Hosts[0].Target.HostID
		settle(t, f, id, time.Now())
		stage := queuedSteps(t, f)
		finishOperation(t, f, stage["left"], host)
		if run := settle(t, f, id, time.Now()); run.State != resource.WorkflowRunRunning || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("with one step open = %+v", run)
		}
		finishOperation(t, f, stage["right"])
		settle(t, f, id, time.Now())
		if run := sent(t, f, id, "undo", []resource.ID{host}); run.State != resource.WorkflowRunCompleted || run.TotalFailures != 1 {
			t.Fatalf("run = %+v", run)
		}
	})
}
