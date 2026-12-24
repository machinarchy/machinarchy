package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The status of a run says, for each stage, step and Host, what happened.
func TestWorkflowRunStatusByStageStepAndHost(t *testing.T) {
	t.Parallel()
	const document = `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - id: stop
        kind: run
        argv: [echo, stop]
        timeoutSeconds: 60
        compensate:
          - {id: undo, kind: run, argv: [echo, undo], timeoutSeconds: 60}
  - steps:
      - {id: start, kind: run, argv: [echo, start], timeoutSeconds: 60, onFailure: compensate}
`
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		started := newRun(t, f, document, 2, 1, 2)
		id, first := started.ID, started.Hosts[0].Target.HostID

		status, err := f.service.GetWorkflowRunStatus(ctx, f.operator, id)
		if err != nil {
			t.Fatal(err)
		}
		if status.WorkflowName != "maintain" || len(status.Stages) != 2 || len(status.Batches) != 2 ||
			status.Batches[0].State != workflowBatchPending || status.Hosts[0].Name != "web-a" || status.Stages[0].Steps[0].Hosts != nil {
			t.Fatalf("new run = %+v", status)
		}

		settle(t, f, id, time.Now())
		finishStep(t, f)
		settle(t, f, id, time.Now())
		finishStep(t, f, first) // start fails, so stop is compensated
		settle(t, f, id, time.Now())
		finishStep(t, f)
		settle(t, f, id, time.Now())
		if status, err = f.service.GetWorkflowRunStatus(ctx, f.operator, id); err != nil {
			t.Fatal(err)
		}
		stop, start := status.Stages[0].Steps[0], status.Stages[1].Steps[0]
		if status.Stages[0].Succeeded != 1 || status.Stages[0].Running != 1 || status.Stages[1].Failed != 1 ||
			len(start.Hosts) != 1 || start.Hosts[0].HostID != first || start.Hosts[0].ErrorClass == "" ||
			start.Hosts[0].OperationID == "" || start.Hosts[0].FinishedAt == nil ||
			len(stop.Compensation) != 1 || stop.Compensation[0].ID != "undo" ||
			stop.Compensation[0].Hosts[0].State != resource.WorkflowStepSucceeded ||
			status.Batches[0].State != workflowBatchFinished || status.Batches[0].Failed != 1 ||
			status.Batches[1].State != workflowBatchRunning {
			t.Fatalf("status = %+v", status)
		}

		if _, err := f.service.GetWorkflowRunStatus(ctx, domain.Principal{UserID: 1, WorkspaceID: f.owner.WorkspaceID + 1, Role: domain.RoleOwner}, id); !errors.Is(err, resource.ErrWorkflowRunNotFound) {
			t.Fatalf("another workspace = %v", err)
		}
	})
}

func TestWorkflowRunHistoryIsNewestFirstAndPaged(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		first := newRun(t, f, twoSteps, 2, 2, 1)
		if _, err := f.service.AbortWorkflowRun(ctx, f.operator, first.ID); err != nil {
			t.Fatal(err)
		}
		second, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain",
			resource.WorkflowRunSettings{HostIDs: []resource.ID{first.Hosts[0].Target.HostID}, BatchSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		// Somebody else resumes it: the history names both.
		if _, err := f.service.PauseWorkflowRun(ctx, f.operator, second.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.ResumeWorkflowRun(ctx, f.owner, second.ID); err != nil {
			t.Fatal(err)
		}
		page, err := f.service.ListWorkflowRuns(ctx, f.operator, "maintain", "", 1)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != second.ID || page.Items[0].Hosts != 1 || page.NextCursor == "" {
			t.Fatalf("first page = %+v, %v", page, err)
		}
		if run := page.Items[0]; run.CreatedByUserID != f.operator.UserID || run.Actor.UserID != f.owner.UserID || f.owner.UserID == f.operator.UserID {
			t.Fatalf("created by %d, resumed by %+v", run.CreatedByUserID, run.Actor)
		}
		page, err = f.service.ListWorkflowRuns(ctx, f.operator, "maintain", resource.ID(page.NextCursor), 10)
		if err != nil || len(page.Items) != 1 || page.Items[0].ID != first.ID || page.Items[0].Hosts != 2 ||
			page.Items[0].State != resource.WorkflowRunAborted || page.NextCursor != "" {
			t.Fatalf("second page = %+v, %v", page, err)
		}
		if _, err := f.service.ListWorkflowRuns(ctx, f.operator, "absent", "", 10); !errors.Is(err, resource.ErrWorkflowNotFound) {
			t.Fatalf("unknown workflow = %v", err)
		}
	})
}
