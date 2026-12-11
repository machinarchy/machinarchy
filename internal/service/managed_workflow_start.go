package service

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Starting the steps of a workflow run that start together (ADR-088 §3, §7): one
// step, or every step of a parallel stage. All of them are checked before
// anything is built, so that a Host that fails a check is sent none of them.

// startingStep is one step about to start, and what its checks found.
type startingStep struct {
	step     resource.WorkflowStep
	position int
	task     resource.TaskSpec
	isTask   bool
	planned  *resource.WorkflowRunPlan
	opened   *openedPlan
	// skipped are the Hosts the condition does not hold for, targets the Hosts
	// that may be sent the step.
	skipped []resource.ID
	targets []resource.OperationTargetSpec
	// disallowed are the Hosts the execution policy refuses the step for. The
	// step counts as failed on them, so its onFailure applies.
	disallowed []resource.ID
}

// startWorkflowSteps builds the Operations of the steps at run.Step for the
// Hosts of the batch that still take steps, and records the steps as started or
// skipped. A halt says why the run must stop instead, also when an enforcing
// Config Policy blocks an apply step; otherwise the decisions to store with the
// Operations are returned. moved is true if the run changed.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *WorkflowStepService) startWorkflowSteps(ctx context.Context, run *resource.WorkflowRun, principal domain.Principal,
	steps []resource.WorkflowStep, now time.Time) (operations []*resource.Operation,
	decisions []*resource.ConfigPolicyDecision, stopped *workflowHalt, moved bool, err error) {
	ctx = domain.WithConfirmedEnvironments(ctx, run.ConfirmedEnvironments)
	refused := map[resource.ID]string{}
	var starting []startingStep
	for offset, step := range steps {
		if step.Kind == resource.StepApproval {
			continue
		}
		next, stopped, err := s.checkWorkflowStep(ctx, run, step, refused)
		if err != nil || stopped != nil {
			return nil, nil, stopped, false, err
		}
		next.position = run.Step + offset
		starting = append(starting, next)
	}
	// Before the run changes: a blocked apply step lets nothing of its stage start.
	for _, next := range starting {
		if next.planned == nil || !next.planned.Apply {
			continue
		}
		var ids []resource.ID
		for _, target := range next.targets {
			if refused[target.HostID] == "" && len(next.planned.Changes[target.HostID]) > 0 {
				ids = append(ids, target.HostID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		decision, err := s.gate.enforceConfigPolicies(domain.WithAuditActor(ctx, domain.AuditActor{Source: workflowRunSource}),
			resource.ConfigPolicyPathWorkflowStep, principal, next.opened.plan, next.opened.assignment, next.opened.parsed, ids)
		if errors.Is(err, resource.ErrConfigPolicyBlocked) {
			return nil, nil, haltPaused("step %s: %v", next.step.ID, err), false, nil
		}
		if err != nil {
			return nil, nil, nil, false, err
		}
		if decision != nil {
			decisions = append(decisions, decision)
		}
	}
	for _, i := range run.Pending() {
		if class := refused[run.Hosts[i].Target.HostID]; class != "" {
			run.Fail(i, class)
			moved = true
		}
	}
	at := now.UTC()
	for _, next := range starting {
		// A result of a Host that is sent nothing.
		ended := func(host resource.ID, state resource.WorkflowResultState, class string) {
			run.Results = append(run.Results, resource.WorkflowStepResult{Step: next.position, StepID: next.step.ID, HostID: host,
				State: state, ErrorClass: class, StartedAt: at, DueAt: at, FinishedAt: &at})
			moved = true
		}
		for _, host := range next.skipped {
			ended(host, resource.WorkflowStepSkipped, resource.WorkflowSkipConditionFalse)
		}
		for _, host := range next.disallowed {
			ended(host, resource.WorkflowStepFailed, workflowExecutionRefused)
		}
		var targets []resource.OperationTargetSpec
		for _, target := range next.targets {
			switch {
			case refused[target.HostID] != "": // by another step of the stage
			case next.planned != nil && next.planned.Apply && len(next.planned.Changes[target.HostID]) == 0:
				// A Host the plan found compliant has nothing to be sent.
				ended(target.HostID, resource.WorkflowStepSucceeded, "")
			default:
				targets = append(targets, target)
			}
		}
		if len(targets) == 0 {
			continue
		}
		built, waves, err := s.workflowStepOperations(ctx, run, principal, next, targets, now)
		if err != nil {
			return nil, nil, nil, false, err
		}
		for _, operation := range built {
			operation.OwnerKind, operation.OwnerID = resource.WorkflowRunOwnerKind, run.ID
			limit := time.Duration(waves*operation.Spec.Task.TimeoutSeconds) * time.Second
			if next.planned != nil && !next.planned.Apply {
				limit = resource.ConfigRolloutGateTimeout
			}
			due := now.Add(limit + resource.WorkflowStepGrace).UTC()
			for _, target := range operation.Spec.Targets {
				run.Results = append(run.Results, resource.WorkflowStepResult{Step: next.position, StepID: next.step.ID, HostID: target.HostID,
					State: resource.WorkflowStepRunning, OperationID: operation.ID, StartedAt: at, DueAt: due})
			}
			operations = append(operations, operation)
			moved = true
		}
	}
	run.CheckAt = nil
	return operations, decisions, nil, moved, nil
}

// checkWorkflowStep applies the step's condition to the Hosts of the batch that
// still take steps, and checks those it holds for. It adds to refused the Hosts
// that must be sent nothing, and changes nothing else.
func (s *WorkflowStepService) checkWorkflowStep(ctx context.Context, run *resource.WorkflowRun, step resource.WorkflowStep,
	refused map[resource.ID]string) (startingStep, *workflowHalt, error) {
	next := startingStep{step: step, planned: run.Plan(step.ID)}
	matched, err := s.workflowCondition(ctx, run.WorkspaceID, step)
	if errors.Is(err, resource.ErrHostGroupNotFound) || errors.Is(err, domain.ErrInvalidInput) {
		return next, haltPaused("the condition of step %s can no longer be evaluated", step.ID), nil
	}
	if err != nil {
		return next, nil, err
	}
	var taking []int
	var ids []resource.ID
	for _, i := range run.Pending() {
		id := run.Hosts[i].Target.HostID
		if step.When != nil && !matched[id] {
			next.skipped = append(next.skipped, id)
			continue
		}
		taking, ids = append(taking, i), append(ids, id)
	}
	if len(taking) == 0 {
		return next, nil, nil
	}
	next.task, next.isTask = step.Execution()
	switch {
	case next.isTask:
		if next.task, err = next.task.Normalized(); err != nil {
			return next, nil, err
		}
		// The setting and allow list may have changed since the run was created.
		if next.task.CheckPolicy(s.rules.policy()) != nil {
			for _, id := range ids {
				refused[id] = workflowExecutionRefused
			}
			next.disallowed = ids
			return next, nil, nil
		}
	case next.planned != nil:
		opened, stopped, err := s.openWorkflowPlan(ctx, run, *next.planned, ids)
		if err != nil || stopped != nil {
			return next, stopped, err
		}
		next.opened = opened
	default:
		return next, haltPaused("step %s cannot be run", step.ID), nil
	}
	for _, i := range taking {
		id := run.Hosts[i].Target.HostID
		if next.planned != nil {
			if class := next.opened.refusal(*next.planned, id); class != "" {
				refused[id] = class
				continue
			}
		}
		current, class, reason, err := s.builder.rolloutTarget(ctx, run.WorkspaceID, run.Hosts[i].Target)
		switch {
		case err != nil:
			return next, nil, err
		case reason != "":
			return next, haltPaused("a Host is in a protected environment the run does not confirm"), nil
		case class != "":
			refused[id] = class
		default:
			next.targets = append(next.targets, current)
		}
	}
	return next, nil, nil
}

// workflowCondition returns the Hosts the step's condition holds for now, as
// stored; nil for a step without one.
func (s *WorkflowStepService) workflowCondition(ctx context.Context, workspaceID domain.WorkspaceID,
	step resource.WorkflowStep) (map[resource.ID]bool, error) {
	if step.When == nil {
		return nil, nil
	}
	set, err := s.targets.resolveTargets(ctx, workspaceID, step.When.HostMatches)
	if err != nil {
		return nil, err
	}
	matched := make(map[resource.ID]bool, len(set.Matched))
	for _, host := range set.Matched {
		matched[host.Metadata.ID] = true
	}
	return matched, nil
}

// workflowStepOperations builds the Operations that send one step to targets.
// waves is how many timeouts the step may take.
func (s *WorkflowStepService) workflowStepOperations(ctx context.Context, run *resource.WorkflowRun, principal domain.Principal,
	next startingStep, targets []resource.OperationTargetSpec, now time.Time) ([]*resource.Operation, int, error) {
	switch {
	case next.isTask:
		return taskOperations(run, principal, next.task, targets, now)
	case next.planned.Apply:
		operations, err := s.applyOperations(ctx, principal, next.opened, *next.planned, targets)
		return operations, 1, err
	}
	operations, err := s.checkOperations(ctx, principal, next.opened, targets, now)
	return operations, 1, err
}

// taskOperations builds the Operation of a run or capability step. waves is how
// many groups its concurrency splits the Hosts into.
func taskOperations(run *resource.WorkflowRun, principal domain.Principal, task resource.TaskSpec,
	targets []resource.OperationTargetSpec, now time.Time) ([]*resource.Operation, int, error) {
	definition, err := task.Definition()
	if err != nil {
		return nil, 0, err
	}
	concurrency, waves := 0, 1
	if definition.Concurrency {
		concurrency = min(len(targets), resource.MaxRunConcurrency)
		waves = (len(targets) + concurrency - 1) / concurrency
	}
	// The run's approval, or the policy asking for none, covers each step.
	operation, err := resource.NewOperation(run.WorkspaceID, resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID},
		resource.OperationSpec{Targets: targets, Task: task, Concurrency: concurrency}, now.UTC())
	if err != nil {
		return nil, 0, err
	}
	return []*resource.Operation{operation}, waves, nil
}
