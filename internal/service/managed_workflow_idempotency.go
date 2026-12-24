package service

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// workflowRunRequest is what an idempotency key of a workflow start stands for:
// the workflow and the settings as the caller gave them. Confirmed environments
// are not part of it (ADR-072 §4).
type workflowRunRequest struct {
	WorkflowID resource.ID `json:"workflowId"`
	resource.WorkflowRunSettings
}

func (r workflowRunRequest) fingerprint() ([]byte, error) {
	// The Hosts stay in the caller's order, which decides their batches.
	if r.FailureThreshold == 0 {
		r.FailureThreshold = 1
	}
	r.Plans = slices.Clone(r.Plans)
	slices.SortFunc(r.Plans, func(a, b resource.WorkflowPlanReference) int {
		return cmp.Or(cmp.Compare(a.PlanID, b.PlanID), cmp.Compare(a.Hash, b.Hash))
	})
	canonical, err := json.Marshal(r)
	if err != nil {
		return nil, fmt.Errorf("encode the workflow start: %w", err)
	}
	return versionedFingerprint(canonical), nil
}

// StartWorkflowRunIdempotent is StartWorkflowRun under the caller's idempotency
// key. A key the caller already used for the same start returns that run as it
// is now, without checking Hosts, plans or policy and without starting anything.
// A refused start does not use the key up.
func (s *WorkflowRunService) StartWorkflowRunIdempotent(ctx context.Context, principal domain.Principal, key, ref string,
	settings resource.WorkflowRunSettings) (*resource.WorkflowRun, error) {
	if err := s.authorizeWorkflowStart(principal); err != nil {
		return nil, err
	}
	if err := validIdempotencyKey(key); err != nil {
		return nil, err
	}
	// By name or by ID it is the same workflow.
	workflow, err := s.workflows.GetWorkflow(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	fingerprint, err := workflowRunRequest{WorkflowID: workflow.ID, WorkflowRunSettings: settings}.fingerprint()
	if err != nil {
		return nil, err
	}
	replay := func() (*resource.WorkflowRun, bool, error) {
		id, stored, err := s.workflowRuns.FindWorkflowRunByKey(ctx, principal.WorkspaceID, principal.UserID, key)
		if errors.Is(err, resource.ErrWorkflowRunNotFound) {
			return nil, false, nil
		}
		if err != nil {
			return nil, false, err
		}
		if !sameFingerprint(stored, fingerprint) {
			return nil, true, resource.ErrIdempotencyKeyReused
		}
		run, err := s.GetWorkflowRun(ctx, principal, id)
		return run, true, err
	}
	return replayOrCreate(replay, func() (*resource.WorkflowRun, error) {
		return s.startWorkflowRun(ctx, principal, string(workflow.ID), settings, idempotency{key: key, fingerprint: fingerprint})
	})
}

// nameBusyRun adds the unfinished run to a refusal because of a busy Host, if
// the principal may see that run.
func (s *WorkflowRunService) nameBusyRun(ctx context.Context, principal domain.Principal, refused error) error {
	var busy *resource.WorkflowHostBusyError
	if !errors.As(refused, &busy) {
		return refused
	}
	if _, err := s.GetWorkflowRun(ctx, principal, busy.RunID); err != nil {
		return resource.ErrWorkflowHostBusy
	}
	return fmt.Errorf("%w: %s", resource.ErrWorkflowHostBusy, busy.RunID)
}
