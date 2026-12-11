package service

import (
	"context"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Compensating the failed Hosts of a workflow run (ADR-088 §7). The run's
// approval covered the compensation steps, so none is asked for. Each is checked
// as any step is; one that may not be sent counts as a failed compensation.

// startWorkflowCompensations builds the Operations of the next compensation step
// of each Host that has one, and records them as started. If any may not be sent,
// it records that, pauses the run and sends nothing.
func (s *WorkflowStepService) startWorkflowCompensations(ctx context.Context, run *resource.WorkflowRun, principal domain.Principal,
	compensating []resource.WorkflowCompensation, now time.Time) ([]*resource.Operation, *workflowHalt, error) {
	ctx = domain.WithConfirmedEnvironments(ctx, run.ConfirmedEnvironments)
	// Hosts at the same compensation step share its Operation.
	next := slices.DeleteFunc(slices.Clone(compensating), func(c resource.WorkflowCompensation) bool { return c.Waiting })
	slices.SortStableFunc(next, func(a, b resource.WorkflowCompensation) int { return a.Position - b.Position })
	at := now.UTC()
	var operations []*resource.Operation
	var started, refused []resource.WorkflowStepResult
	for len(next) > 0 {
		end := 1
		for end < len(next) && next[end].Position == next[0].Position {
			end++
		}
		group := next[:end]
		next = next[end:]
		step, position := group[0].Step, group[0].Position
		task, _ := step.Execution()
		task, err := task.Normalized()
		if err != nil {
			return nil, nil, err
		}
		allowed := task.CheckPolicy(s.rules.policy()) == nil
		result := func(host resource.ID, state resource.WorkflowResultState) resource.WorkflowStepResult {
			return resource.WorkflowStepResult{Step: position, StepID: step.ID, HostID: host, State: state, StartedAt: at, DueAt: at}
		}
		refuse := func(host resource.ID, class string) {
			failed := result(host, resource.WorkflowStepFailed)
			failed.ErrorClass, failed.FinishedAt = class, &at
			refused = append(refused, failed)
		}
		var targets []resource.OperationTargetSpec
		for _, c := range group {
			planned := run.Hosts[c.Host].Target
			if !allowed {
				refuse(planned.HostID, workflowExecutionRefused)
				continue
			}
			current, class, reason, err := s.builder.rolloutTarget(ctx, run.WorkspaceID, planned)
			switch {
			case err != nil:
				return nil, nil, err
			case reason != "":
				return nil, haltPaused("a Host is in a protected environment the run does not confirm"), nil
			case class != "":
				refuse(planned.HostID, class)
			default:
				targets = append(targets, current)
			}
		}
		if len(targets) == 0 {
			continue
		}
		built, waves, err := taskOperations(run, principal, task, targets, now)
		if err != nil {
			return nil, nil, err
		}
		for _, operation := range built {
			operation.OwnerKind, operation.OwnerID = resource.WorkflowRunOwnerKind, run.ID
			due := now.Add(time.Duration(waves*operation.Spec.Task.TimeoutSeconds)*time.Second + resource.WorkflowStepGrace).UTC()
			for _, target := range operation.Spec.Targets {
				sent := result(target.HostID, resource.WorkflowStepRunning)
				sent.OperationID, sent.DueAt = operation.ID, due
				started = append(started, sent)
			}
			operations = append(operations, operation)
		}
	}
	if len(refused) > 0 {
		run.Results = append(run.Results, refused...)
		return nil, haltPaused(resource.WorkflowCompensationFailed), nil
	}
	run.Results = append(run.Results, started...)
	return operations, nil, nil
}
