package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// States of an apply and of one of its Hosts. An apply stores no results: they
// are the results of its config.apply Operations, as for a plan.
const (
	ConfigApplyPending  = "pending"
	ConfigApplyComplete = "complete"
	// ConfigApplyExpired: output retention cleared a result.
	ConfigApplyExpired = "expired"

	// ConfigHostApplied: the Host answered for every item it was sent; an item
	// may still have failed.
	ConfigHostApplied = "applied"
)

// ConfigApplyView is the latest apply of a plan with what it has done so far.
// It lists only the Hosts and items the apply sends.
type ConfigApplyView struct {
	PlanID resource.ID `json:"planId"`
	// RolloutID is set when the apply is released in batches (ADR-085). Hosts
	// then lists only those released so far.
	RolloutID    resource.ID           `json:"rolloutId,omitempty"`
	AssignmentID resource.ID           `json:"assignmentId"`
	Revision     uint64                `json:"revision"`
	CreatedAt    time.Time             `json:"createdAt"`
	CreatedBy    resource.ActorRef     `json:"createdBy"`
	State        string                `json:"state"`
	Hosts        []ConfigApplyHostView `json:"hosts"`
}

// ConfigApplyHostView is one Host of an apply. Items is empty until the Host
// answers, and stays empty when the task failed as a whole: after an
// outcome_unknown the next plan shows the state of the Host.
type ConfigApplyHostView struct {
	HostID      resource.ID           `json:"hostId"`
	Name        string                `json:"name"`
	OperationID resource.ID           `json:"operationId"`
	State       string                `json:"state"`
	ErrorClass  string                `json:"errorClass,omitempty"`
	Items       []ConfigApplyItemView `json:"items"`
}

// ConfigApplyItemView is one item on one Host (item provider contract §4).
type ConfigApplyItemView struct {
	ID     string              `json:"id"`
	Type   string              `json:"type"`
	Status configv1.Status     `json:"status" swaggertype:"string" enums:"unchanged,changed,failed,not_run,unknown,skipped"`
	Error  *configv1.ItemError `json:"error,omitempty" swaggertype:"object"`
	// BlockedBy lists the direct dependencies that stopped a skipped item.
	BlockedBy          []string          `json:"blockedBy,omitempty"`
	Changes            []configv1.Change `json:"changes,omitempty" swaggertype:"array,object"`
	HostMayHaveChanged bool              `json:"hostMayHaveChanged"`
	Truncated          bool              `json:"truncated,omitempty"`
}

// GetConfigApply reads the latest apply of a plan. Without runs:execute on
// every Host of the plan the changes and messages are left out.
func (s *ConfigApplyService) GetConfigApply(ctx context.Context, principal domain.Principal, planID resource.ID) (*ConfigApplyView, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	plan, err := s.configurations.GetConfigPlan(ctx, principal.WorkspaceID, planID)
	if err != nil {
		return nil, err
	}
	ids, err := s.configurations.ListConfigApplyOperations(ctx, principal.WorkspaceID, planID)
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, resource.ErrConfigApplyNotFound
	}
	operations := make([]*resource.Operation, len(ids))
	for i, id := range ids {
		if operations[i], err = s.operations.GetOperation(ctx, principal.WorkspaceID, id); err != nil {
			return nil, err
		}
	}
	detailed, err := s.reader.runsOnPlan(ctx, principal, plan)
	if err != nil {
		return nil, err
	}
	view, err := configApplyView(plan, operations, detailed)
	if err != nil {
		return nil, err
	}
	if operations[0].OwnerKind == resource.WorkflowRunOwnerKind && s.workflowRuns != nil {
		run, err := s.workflowRuns.GetWorkflowRun(ctx, principal.WorkspaceID, operations[0].OwnerID)
		if err != nil {
			return nil, err
		}
		// Between batches every Operation has ended, but the apply has not.
		if !run.State.Final() {
			view.State = ConfigApplyPending
		}
	}
	if view.RolloutID == "" {
		return view, nil
	}
	if s.rollouts == nil {
		return nil, errNoRollouts
	}
	rollout, err := s.rollouts.GetConfigRollout(ctx, principal.WorkspaceID, view.RolloutID)
	if err != nil {
		return nil, err
	}
	// Between batches every Operation has ended, but the apply has not.
	if !rollout.State.Final() {
		view.State = ConfigApplyPending
	}
	return view, nil
}

// configApplyView reads the Operations of one apply, Hosts in plan order.
func configApplyView(plan *resource.ConfigPlan, operations []*resource.Operation, detailed bool) (*ConfigApplyView, error) {
	view := &ConfigApplyView{PlanID: plan.ID, AssignmentID: plan.AssignmentID, Revision: plan.Revision,
		CreatedAt: operations[0].CreatedAt, CreatedBy: operations[0].CreatedBy, State: ConfigApplyComplete, Hosts: []ConfigApplyHostView{}}
	if operations[0].OwnerKind == resource.RolloutOwnerKind {
		view.RolloutID = operations[0].OwnerID
	}
	hosts := map[resource.ID]ConfigApplyHostView{}
	expired := false
	for _, operation := range operations {
		input, err := configv1.DecodeTaskInput(operation.Spec.Task.Input, true)
		if err != nil {
			return nil, errors.New("read a stored config apply")
		}
		if !operation.IsTerminal() {
			view.State = ConfigApplyPending
		}
		for i := range operation.Status.Targets {
			target := &operation.Status.Targets[i]
			expired = expired || target.OutputExpired
			hosts[target.Spec.HostID] = applyHostView(operation, target, input.Items, detailed)
		}
	}
	if expired && view.State == ConfigApplyComplete {
		view.State = ConfigApplyExpired
	}
	for _, host := range plan.Hosts {
		if entry, ok := hosts[host.Target.HostID]; ok {
			view.Hosts = append(view.Hosts, entry)
		}
	}
	return view, nil
}

func applyHostView(operation *resource.Operation, target *resource.OperationTarget, sent []configv1.TaskItem, detailed bool) ConfigApplyHostView {
	view := ConfigApplyHostView{HostID: target.Spec.HostID, Name: target.Spec.DisplayName, OperationID: operation.ID,
		State: ConfigHostApplied, Items: []ConfigApplyItemView{}}
	switch {
	case target.State == resource.TargetPending || target.State == resource.TargetRunning:
		view.State = ConfigHostPending
		// An apply refused or expired while held ends with nothing sent.
		if operation.IsTerminal() {
			view.State, view.ErrorClass = ConfigHostFailed, strings.ToLower(string(operation.Status.State))
		}
		return view
	case target.State != resource.TargetSucceeded && !itemsFailed(target):
		view.State, view.ErrorClass = ConfigHostFailed, strings.ToLower(string(target.State))
		if target.Result != nil && target.Result.ErrorClass != "" {
			view.ErrorClass = string(target.Result.ErrorClass)
		}
		return view
	case target.OutputExpired:
		return view
	}
	var results []configv1.ItemResult
	ok := target.Result != nil
	if ok {
		results, ok = resource.DecodeConfigResults(target.Result.Output, sent, true)
	}
	if !ok {
		view.State, view.ErrorClass = ConfigHostFailed, string(resource.ErrorClassInvalidResult)
		return view
	}
	for _, result := range results {
		item := ConfigApplyItemView{ID: result.ID, Type: result.Type, Status: result.Status, Error: result.Error,
			HostMayHaveChanged: result.HostMayHaveChanged, BlockedBy: result.BlockedBy}
		if detailed {
			item.Changes, item.Truncated = result.Changes, result.Truncated
		} else if item.Error != nil {
			item.Error = &configv1.ItemError{Class: item.Error.Class}
		}
		view.Items = append(view.Items, item)
	}
	return view
}
