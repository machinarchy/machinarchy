package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Advancing a workflow run (ADR-088 §4, §7, §8). Each call records the results
// of started steps and then does at most one thing: abort, complete, pause, ask
// for an approval, start a batch or start a step. It writes once, against the
// revision it read, so a restart or a second replica cannot start a step twice.
// Whatever cannot be verified before a step starts pauses the run.

// workflowRunSource is the actor of the audit events of automatic steps.
const workflowRunSource = "workflow-controller"

// Error classes of a Host or step result that has no target result of its own.
// A Host that is no longer as planned has the classes of a rollout.
const (
	workflowTimedOut         = "timed_out"
	workflowExecutionRefused = "execution_refused"
	workflowEnforced         = "enforced"
)

// WorkflowRunSource finds the runs to advance.
type WorkflowRunSource interface {
	ListActiveWorkflowRunKeys(ctx context.Context, after resource.WorkflowRunKey, limit int) ([]resource.WorkflowRunKey, error)
}

// WorkflowRunSource finds the runs this service can advance.
func (s *ManagedResourceService) WorkflowRunSource() (WorkflowRunSource, error) {
	if s.workflowRuns == nil || s.workflows == nil || s.identities == nil || s.configurations == nil || s.pauses == nil {
		return nil, errors.New("this service cannot advance workflow runs")
	}
	return s.workflowRuns, nil
}

// StepWorkflowRun advances one run as far as it can go now and returns it as
// stored, with changed true if this call wrote it. It returns nil for a run that
// is gone or that someone else wrote first.
func (s *ManagedResourceService) StepWorkflowRun(ctx context.Context, workspaceID int, id resource.ID, now time.Time) (*resource.WorkflowRun, bool, error) {
	if _, err := s.WorkflowRunSource(); err != nil {
		return nil, false, err
	}
	run, err := s.workflowRuns.GetWorkflowRun(ctx, workspaceID, id)
	if errors.Is(err, resource.ErrWorkflowRunNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	changed, err := s.recordWorkflowResults(ctx, run, now)
	if err != nil {
		return nil, false, err
	}
	var operations []*resource.Operation
	to := func(state resource.WorkflowRunState, reason string) {
		run.State, run.Reason, changed = state, reason, true
	}
	switch {
	case run.State.Final():
	case !now.Before(run.ExpiresAt):
		to(resource.WorkflowRunAborted, "the run is older than its lifetime")
	case run.State == resource.WorkflowRunPendingApproval:
		if approval, _ := run.WaitingApproval(); approval == nil || !now.Before(approval.ExpiresAt) {
			to(resource.WorkflowRunAborted, "nobody approved the run in time")
		}
	case run.State == resource.WorkflowRunRunning:
		var moved bool
		if operations, moved, err = s.advanceWorkflowRun(ctx, run, now); err != nil {
			return nil, false, err
		}
		changed = changed || moved
	}
	if !changed {
		return run, false, nil
	}
	run.UpdatedAt = now.UTC()
	err = s.workflowRuns.CommitWorkflowRun(domain.WithAuditActor(ctx, domain.AuditActor{Source: workflowRunSource}), run, operations)
	if errors.Is(err, resource.ErrConflict) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return run, true, nil
}

// recordWorkflowResults takes over the final target states of the running
// steps. A Host without a result when its step is due counts as failed, and the
// Operation it is in is cancelled.
func (s *ManagedResourceService) recordWorkflowResults(ctx context.Context, run *resource.WorkflowRun, now time.Time) (bool, error) {
	changed := false
	operations := map[resource.ID]*resource.Operation{}
	overdue := map[resource.ID]*resource.Operation{}
	for i := range run.Results {
		result := &run.Results[i]
		if result.State != resource.WorkflowStepRunning {
			continue
		}
		op, read := operations[result.OperationID]
		if !read {
			var err error
			op, err = s.operations.GetOperation(ctx, run.WorkspaceID, result.OperationID)
			if err != nil && !errors.Is(err, resource.ErrOperationNotFound) {
				return false, err
			}
			operations[result.OperationID] = op
		}
		class := ""
		if op == nil {
			class = rolloutOperationMissing
		} else {
			j := slices.IndexFunc(op.Status.Targets, func(t resource.OperationTarget) bool { return t.Spec.HostID == result.HostID })
			switch {
			case j >= 0 && op.Status.Targets[j].State == resource.TargetSucceeded:
			case j >= 0 && resource.TargetProgress(op.Status.Targets[j].State) == 2:
				class = string(op.Status.Targets[j].State)
				if r := op.Status.Targets[j].Result; r != nil && r.ErrorClass != "" {
					class = r.ErrorClass
				}
			case op.IsTerminal():
				// An Operation that ended without an answer for the Host.
				class = string(op.Status.State)
			case !now.Before(result.DueAt):
				class = workflowTimedOut
				overdue[op.ID] = op
			default:
				continue
			}
		}
		at := now.UTC()
		result.State, result.ErrorClass, result.FinishedAt = resource.WorkflowStepSucceeded, class, &at
		changed = true
		if class == "" {
			continue
		}
		result.State = resource.WorkflowStepFailed
		h := slices.IndexFunc(run.Hosts, func(h resource.WorkflowRunHost) bool { return h.Target.HostID == result.HostID })
		if h >= 0 && run.Hosts[h].State == resource.WorkflowHostPending {
			run.Fail(h, class)
		}
	}
	// Cancelled before the write: if that fails, the next step does both again.
	for _, op := range overdue {
		if op.Status.CancelAsked {
			continue
		}
		expected := op.Revision
		if err := op.RequestCancel(now.UTC()); err != nil {
			return false, fmt.Errorf("cancel an overdue step: %w", err)
		}
		if err := s.operations.UpdateOperation(ctx, op, expected); err != nil {
			return false, fmt.Errorf("cancel an overdue step: %w", err)
		}
	}
	return changed, nil
}

// advanceWorkflowRun moves a running run on. It returns the Operation of a step
// that starts, and whether it changed the run.
func (s *ManagedResourceService) advanceWorkflowRun(ctx context.Context, run *resource.WorkflowRun,
	now time.Time) ([]*resource.Operation, bool, error) {
	version, document, err := s.workflowDocument(ctx, run.WorkspaceID, run.WorkflowID, run.Version)
	if err != nil {
		return nil, false, err
	}
	pause := func(reason string) ([]*resource.Operation, bool, error) {
		run.State, run.Reason = resource.WorkflowRunPaused, reason
		return nil, true, nil
	}
	if version.SHA256 != run.DocumentSHA256 {
		return pause("the workflow version is not the one the run was created with")
	}
	steps := document.Steps()
	changed := false
	// A step every Host has ended is behind the run.
	running := run.Unreported()
	if !running && run.Started() {
		run.Step++
		changed = true
	}
	// The current batch is done when no step is left, or no Host to take one.
	done := run.Batch == 0
	if run.Batch > 0 && !running {
		if run.Step >= len(steps) {
			for _, i := range run.Pending() {
				run.Hosts[i].State = resource.WorkflowHostSucceeded
				changed = true
			}
		}
		done = len(run.Pending()) == 0
		if done && run.Batch == run.LastBatch() {
			run.State, run.Reason = resource.WorkflowRunCompleted, ""
			return nil, true, nil
		}
	}
	if run.Failures >= run.FailureThreshold {
		return pause(fmt.Sprintf("%d Host(s) failed, reaching the failure threshold of %d", run.Failures, run.FailureThreshold))
	}
	if running {
		return nil, changed, nil
	}

	principal, reason, err := s.storedPrincipal(ctx, run.Actor.UserID, run.Actor.APITokenID, run.WorkspaceID, now)
	if err != nil {
		return nil, false, err
	}
	if reason != "" {
		return pause("whoever created or last resumed the run can no longer run it: " + reason)
	}
	if reason, err := s.workflowApprovalReason(ctx, run, document); err != nil {
		return nil, false, err
	} else if reason != "" {
		return pause(reason)
	}
	if done {
		return s.startWorkflowBatch(ctx, run, now)
	}

	step := steps[run.Step]
	if step.Kind == resource.StepApproval {
		approval := run.StepApproval(step.ID)
		if approval == nil {
			run.StepApprovals = append(run.StepApprovals, resource.WorkflowStepApproval{StepID: step.ID,
				Approval: resource.OperationApproval{ExpiresAt: now.Add(s.approvalTTL()).UTC()}})
			run.State, run.Reason = resource.WorkflowRunPendingApproval, "step "+step.ID+" waits for approval"
			return nil, true, nil
		}
		if approval.Decision != resource.ApprovalApproved {
			return pause("step " + step.ID + " is not approved")
		}
		run.Step++ // approved once for every batch
		return nil, true, nil
	}
	operation, reason, moved, err := s.startWorkflowStep(ctx, run, principal, step, now)
	if err != nil {
		return nil, false, err
	}
	if reason != "" {
		return pause(reason)
	}
	if operation == nil {
		return nil, changed || moved, nil
	}
	return []*resource.Operation{operation}, true, nil
}

// workflowApprovalReason says why the run's approvals, or the lack of one, no
// longer allow a step.
func (s *ManagedResourceService) workflowApprovalReason(ctx context.Context, run *resource.WorkflowRun,
	document resource.WorkflowDocument) (string, error) {
	var approvals []resource.OperationApproval
	if run.Approval != nil {
		if run.Approval.Decision != resource.ApprovalApproved {
			return "the run is not approved", nil
		}
		approvals = append(approvals, *run.Approval)
	} else if slices.ContainsFunc(document.Tasks(), func(t resource.TaskSpec) bool { return t.NeedsApproval(s.approval, len(run.Hosts)) }) {
		return "the policy now requires approval and the run has none", nil
	}
	for _, step := range run.StepApprovals {
		if step.Approval.Decision == resource.ApprovalApproved {
			approvals = append(approvals, step.Approval)
		}
	}
	for _, approval := range approvals {
		role, err := s.identities.GetWorkspaceRole(ctx, approval.DecidedByUserID, run.WorkspaceID)
		if errors.Is(err, domain.ErrMembershipNotFound) || err == nil && !role.Allows(domain.PermissionRunsApprove) {
			return "whoever approved the run can no longer approve", nil
		}
		if err != nil {
			return "", fmt.Errorf("read the approver's membership: %w", err)
		}
	}
	return "", nil
}

// startWorkflowBatch moves to the next batch after checking its Hosts. A Host
// that fails a check is sent nothing and counts as failed (ADR-088 §4).
func (s *ManagedResourceService) startWorkflowBatch(ctx context.Context, run *resource.WorkflowRun,
	now time.Time) ([]*resource.Operation, bool, error) {
	var matched map[resource.ID]bool
	if run.Targets != nil {
		set, err := s.resolveTargets(ctx, run.WorkspaceID, *run.Targets)
		if errors.Is(err, resource.ErrHostGroupNotFound) {
			run.State, run.Reason = resource.WorkflowRunPaused, "a group of the run's target rule is gone"
			return nil, true, nil
		}
		if err != nil {
			return nil, false, err
		}
		matched = map[resource.ID]bool{}
		for _, host := range set.Matched {
			matched[host.Metadata.ID] = true
		}
	}
	enforced, err := s.enforcedHosts(ctx, run.WorkspaceID, now)
	if err != nil {
		return nil, false, err
	}
	run.Batch, run.Step = run.Batch+1, 0
	for _, i := range run.Pending() {
		id := run.Hosts[i].Target.HostID
		switch {
		case matched != nil && !matched[id]:
			run.Fail(i, rolloutNotMatched)
		case enforced[id]:
			run.Fail(i, workflowEnforced)
		}
	}
	return nil, true, nil
}

// enforcedHosts are the Hosts that an enforce assignment could change now: it
// matches them and no active window or suppression covers them.
func (s *ManagedResourceService) enforcedHosts(ctx context.Context, workspaceID int, now time.Time) (map[resource.ID]bool, error) {
	enforced := map[resource.ID]bool{}
	var after resource.ID
	for {
		page, err := s.configurations.ListConfigAssignments(ctx, workspaceID, after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		for _, assignment := range page {
			if assignment.Mode != resource.ModeEnforce {
				continue
			}
			set, err := s.resolveTargets(ctx, workspaceID, assignment.Targets)
			if errors.Is(err, resource.ErrHostGroupNotFound) {
				continue // such an assignment matches nothing and enforces nothing
			}
			if err != nil {
				return nil, err
			}
			pauses, err := s.pauses.ListConfigEnforcementPauses(ctx, workspaceID, assignment.ID, now)
			if err != nil {
				return nil, err
			}
			for _, host := range set.Matched {
				id := host.Metadata.ID
				if !slices.ContainsFunc(pauses, func(p resource.ConfigEnforcementPause) bool {
					return p.Active(now) && (p.HostID == "" || p.HostID == id)
				}) {
					enforced[id] = true
				}
			}
		}
		if len(page) < resource.MaxPageSize {
			return enforced, nil
		}
		after = page[len(page)-1].ID
	}
}

// startWorkflowStep builds the Operation of the current step for the Hosts of
// the batch that still take steps, and records it as started. A reason says why
// the run must pause. moved is true if Hosts failed instead and there is no
// Operation.
func (s *ManagedResourceService) startWorkflowStep(ctx context.Context, run *resource.WorkflowRun, principal domain.Principal,
	step resource.WorkflowStep, now time.Time) (operation *resource.Operation, reason string, moved bool, err error) {
	task, ok := step.Execution()
	if !ok {
		return nil, "step " + step.ID + " cannot be run", false, nil
	}
	if task, err = task.Normalized(); err != nil {
		return nil, "", false, err
	}
	definition, err := task.Definition()
	if err != nil {
		return nil, "", false, err
	}
	// The setting and allow list may have changed since the run was created.
	if err := task.CheckPolicy(s.policy()); err != nil {
		for _, i := range run.Pending() {
			run.Fail(i, workflowExecutionRefused)
		}
		return nil, "", true, nil
	}
	ctx = domain.WithConfirmedEnvironments(ctx, run.ConfirmedEnvironments)
	var targets []resource.OperationTargetSpec
	for _, i := range run.Pending() {
		current, class, reason, err := s.rolloutTarget(ctx, run.WorkspaceID, run.Hosts[i].Target)
		switch {
		case err != nil:
			return nil, "", false, err
		case reason != "":
			return nil, "a Host is in a protected environment the run does not confirm", false, nil
		case class != "":
			run.Fail(i, class)
			moved = true
			continue
		}
		targets = append(targets, current)
	}
	if len(targets) == 0 {
		return nil, "", moved, nil
	}
	concurrency, waves := 0, 1
	if definition.Concurrency {
		concurrency = min(len(targets), resource.MaxRunConcurrency)
		waves = (len(targets) + concurrency - 1) / concurrency
	}
	actor := resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
	// The run's approval, or the policy asking for none, covers each step.
	operation, err = resource.NewOperation(run.WorkspaceID, actor,
		resource.OperationSpec{Targets: targets, Task: task, Concurrency: concurrency}, now.UTC())
	if err != nil {
		return nil, "", false, err
	}
	operation.OwnerKind, operation.OwnerID = resource.WorkflowRunOwnerKind, run.ID
	due := now.Add(time.Duration(waves*task.TimeoutSeconds)*time.Second + resource.WorkflowStepGrace).UTC()
	for _, target := range targets {
		run.Results = append(run.Results, resource.WorkflowStepResult{Step: run.Step, StepID: step.ID, HostID: target.HostID,
			State: resource.WorkflowStepRunning, OperationID: operation.ID, StartedAt: now.UTC(), DueAt: due})
	}
	return operation, "", moved, nil
}
