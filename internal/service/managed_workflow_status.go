package service

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// What people read about a workflow run (ADR-088 §9): its state, its batches,
// and for each stage, step and Host what happened. It holds no arguments, so
// operations:read is enough.

// Batch states of a workflow run.
const (
	workflowBatchPending  = "pending"
	workflowBatchRunning  = "running"
	workflowBatchFinished = "finished"
)

// WorkflowRunView is a run as a person reads it.
type WorkflowRunView struct {
	resource.WorkflowRun
	WorkflowName string `json:"workflowName"`
	// WaitingStep is set in pending_approval: the approval step that waits, ""
	// for the approval before the first step.
	WaitingStep *string             `json:"waitingStep,omitempty"`
	Plans       []WorkflowPlanView  `json:"plans,omitempty"`
	Batches     []WorkflowBatchView `json:"batches"`
	Hosts       []WorkflowHostView  `json:"hosts"`
	Stages      []WorkflowStageView `json:"stages"`
}

// WorkflowPlanView names the reviewed plan of a step.
type WorkflowPlanView struct {
	StepID       string      `json:"stepId"`
	AssignmentID resource.ID `json:"assignmentId"`
	PlanID       resource.ID `json:"planId"`
	Hash         string      `json:"hash"`
}

// WorkflowBatchView counts the Hosts of one batch.
type WorkflowBatchView struct {
	Number    int    `json:"number"`
	State     string `json:"state" enums:"pending,running,finished"`
	Hosts     int    `json:"hosts"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
}

// WorkflowHostView is one Host of the run.
type WorkflowHostView struct {
	HostID resource.ID `json:"hostId"`
	// Name is empty when the Host was deleted.
	Name       string                     `json:"name"`
	Batch      int                        `json:"batch"`
	State      resource.WorkflowHostState `json:"state"`
	ErrorClass string                     `json:"errorClass,omitempty"`
}

// WorkflowStageView is one stage of the version the run pins.
type WorkflowStageView struct {
	Number   int  `json:"number"`
	Parallel bool `json:"parallel,omitempty"`
	// Running, Succeeded, Failed and Skipped count the results of the stage's
	// steps, compensation not included.
	Running   int                `json:"running"`
	Succeeded int                `json:"succeeded"`
	Failed    int                `json:"failed"`
	Skipped   int                `json:"skipped"`
	Steps     []WorkflowStepView `json:"steps"`
}

// WorkflowStepView is one step with what happened on each Host. A Host that is
// not listed has not taken the step.
type WorkflowStepView struct {
	ID    string               `json:"id"`
	Kind  string               `json:"kind"`
	Hosts []WorkflowResultView `json:"hosts,omitempty"`
	// Compensation are the compensate steps of this step that were taken.
	Compensation []WorkflowStepView `json:"compensation,omitempty"`
}

// WorkflowResultView is one step on one Host.
type WorkflowResultView struct {
	HostID resource.ID                  `json:"hostId"`
	State  resource.WorkflowResultState `json:"state"`
	// ErrorClass says why the step failed or was skipped.
	ErrorClass  string      `json:"errorClass,omitempty"`
	OperationID resource.ID `json:"operationId,omitempty"`
	StartedAt   time.Time   `json:"startedAt"`
	FinishedAt  *time.Time  `json:"finishedAt,omitempty"`
}

// GetWorkflowRunStatus reads a run with its stages, steps and Hosts.
func (s *WorkflowRunService) GetWorkflowRunStatus(ctx context.Context, principal domain.Principal, id resource.ID) (*WorkflowRunView, error) {
	run, err := s.GetWorkflowRun(ctx, principal, id)
	if err != nil {
		return nil, err
	}
	workflow, err := s.workflows.GetWorkflow(ctx, run.WorkspaceID, string(run.WorkflowID))
	if err != nil {
		return nil, err
	}
	_, document, err := s.workflowService.workflowDocument(ctx, run.WorkspaceID, run.WorkflowID, run.Version)
	if err != nil {
		return nil, err
	}
	view := workflowRunView(run, document)
	view.WorkflowName = workflow.Name
	for i := range view.Hosts {
		host, err := s.hosts.GetHost(ctx, run.WorkspaceID, view.Hosts[i].HostID)
		if errors.Is(err, resource.ErrHostNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		view.Hosts[i].Name = host.Metadata.Name
	}
	return view, nil
}

// workflowRunView arranges the results of a run by the stages of its version.
//
//nolint:gocognit // predates the limit; split when next reworked
func workflowRunView(run *resource.WorkflowRun, document resource.WorkflowDocument) *WorkflowRunView {
	view := &WorkflowRunView{WorkflowRun: *run}
	if approval, step := run.WaitingApproval(); approval != nil {
		view.WaitingStep = &step
	}
	for _, plan := range run.Plans {
		view.Plans = append(view.Plans, WorkflowPlanView{StepID: plan.StepID, AssignmentID: plan.AssignmentID, PlanID: plan.PlanID, Hash: plan.Hash})
	}
	for _, host := range run.Hosts {
		if len(view.Batches) < host.Batch {
			state := workflowBatchPending
			switch {
			case host.Batch < run.Batch || (host.Batch == run.Batch && run.State == resource.WorkflowRunCompleted):
				state = workflowBatchFinished
			case host.Batch == run.Batch:
				state = workflowBatchRunning
			}
			view.Batches = append(view.Batches, WorkflowBatchView{Number: host.Batch, State: state})
		}
		batch := &view.Batches[host.Batch-1]
		batch.Hosts++
		switch host.State { //nolint:exhaustive // pending Hosts are not tallied
		case resource.WorkflowHostSucceeded:
			batch.Succeeded++
		case resource.WorkflowHostFailed:
			batch.Failed++
		}
		view.Hosts = append(view.Hosts, WorkflowHostView{HostID: host.Target.HostID, Batch: host.Batch, State: host.State, ErrorClass: host.ErrorClass})
	}
	// results returns those of the step with this ID, which is unique within a
	// version, compensation steps included.
	results := func(stepID string) []WorkflowResultView {
		var found []WorkflowResultView
		for _, r := range run.Results {
			if r.StepID == stepID {
				found = append(found, WorkflowResultView{HostID: r.HostID, State: r.State, ErrorClass: r.ErrorClass,
					OperationID: r.OperationID, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt})
			}
		}
		return found
	}
	for i, stage := range document.Stages {
		shown := WorkflowStageView{Number: i + 1, Parallel: stage.Parallel}
		for _, step := range stage.Steps {
			item := WorkflowStepView{ID: step.ID, Kind: step.Kind, Hosts: results(step.ID)}
			for _, result := range item.Hosts {
				switch result.State {
				case resource.WorkflowStepRunning:
					shown.Running++
				case resource.WorkflowStepSucceeded:
					shown.Succeeded++
				case resource.WorkflowStepFailed:
					shown.Failed++
				case resource.WorkflowStepSkipped:
					shown.Skipped++
				}
			}
			for _, compensate := range step.Compensate {
				if taken := results(compensate.ID); len(taken) > 0 {
					item.Compensation = append(item.Compensation, WorkflowStepView{ID: compensate.ID, Kind: compensate.Kind, Hosts: taken})
				}
			}
			shown.Steps = append(shown.Steps, item)
		}
		view.Stages = append(view.Stages, shown)
	}
	// Results are listed under their steps; Hosts and Plans have views of their own.
	view.WorkflowRun.Hosts, view.Results, view.WorkflowRun.Plans = nil, nil, nil
	return view
}

// ListWorkflowRuns lists the runs of the workflow ref names, newest first.
func (s *WorkflowRunService) ListWorkflowRuns(ctx context.Context, principal domain.Principal, ref string,
	after resource.ID, limit int) (*resource.Page[resource.WorkflowRunSummary], error) {
	if err := s.authorizeWorkflowRuns(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	workflow, err := s.workflows.GetWorkflow(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.workflowRuns.ListWorkflowRuns(ctx, principal.WorkspaceID, workflow.ID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.WorkflowRunSummary]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}
