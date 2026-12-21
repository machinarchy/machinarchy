package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Advancing a workflow run (ADR-088 §4, §7, §8). Each call records the results
// of started steps and then does at most one thing: abort, complete, pause, ask
// for an approval, start a batch, start a step or all steps of a parallel stage,
// or start compensation steps. It writes once, against the revision it read, so a restart or a second replica cannot start a step twice.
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
func (s *WorkflowStepService) WorkflowRunSource() (WorkflowRunSource, error) {
	if s.workflowRuns == nil || s.workflows == nil || s.identities == nil || s.configurations == nil || s.pauses == nil {
		return nil, errors.New("this service cannot advance workflow runs")
	}
	return s.workflowRuns, nil
}

// StepWorkflowRun advances one run as far as it can go now and returns it as
// stored, with changed true if this call wrote it. It returns nil for a run that
// is gone or that someone else wrote first.
func (s *WorkflowStepService) StepWorkflowRun(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.WorkflowRun, bool, error) {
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
	var decisions []*resource.ConfigPolicyDecision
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
		if operations, decisions, moved, err = s.advanceWorkflowRun(ctx, run, now); err != nil {
			return nil, false, err
		}
		changed = changed || moved
	}
	if !changed {
		return run, false, nil
	}
	run.UpdatedAt = now.UTC()
	err = s.workflowRuns.CommitWorkflowRun(domain.WithAuditActor(ctx, domain.AuditActor{Source: workflowRunSource}), run, operations, decisions...)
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
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *WorkflowStepService) recordWorkflowResults(ctx context.Context, run *resource.WorkflowRun, now time.Time) (bool, error) {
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
			case j >= 0 && op.Spec.Task.Name == agentv1.TaskConfigObserve && resource.TargetProgress(op.Status.Targets[j].State) == 2:
				// A health check passes only if every item is compliant.
				class = gateTargetClass(op.Spec.Task, op.Status.Targets[j])
			case j >= 0 && op.Status.Targets[j].State == resource.TargetSucceeded:
			case j >= 0 && resource.TargetProgress(op.Status.Targets[j].State) == 2:
				class = string(op.Status.Targets[j].State)
				if r := op.Status.Targets[j].Result; r != nil && r.ErrorClass != "" {
					class = string(r.ErrorClass)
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
		// A failed compensation pauses the run whatever its threshold.
		if result.Compensation() && run.State == resource.WorkflowRunRunning {
			run.State, run.Reason = resource.WorkflowRunPaused, resource.WorkflowCompensationFailed
		}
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

// advanceWorkflowRun moves a running run on. It returns the Operations of a
// step that starts, the Config Policy decisions that allowed them, and whether
// it changed the run.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *WorkflowStepService) advanceWorkflowRun(ctx context.Context, run *resource.WorkflowRun,
	now time.Time) ([]*resource.Operation, []*resource.ConfigPolicyDecision, bool, error) {
	version, document, err := s.workflowService.workflowDocument(ctx, run.WorkspaceID, run.WorkflowID, run.Version)
	if err != nil {
		return nil, nil, false, err
	}
	pause := func(reason string) ([]*resource.Operation, []*resource.ConfigPolicyDecision, bool, error) {
		run.State, run.Reason = resource.WorkflowRunPaused, reason
		return nil, nil, true, nil
	}
	if version.SHA256 != run.DocumentSHA256 {
		return pause("the workflow version is not the one the run was created with")
	}
	changed := false
	// The step, or parallel stage, that every Host has ended is behind the run.
	together := document.Together(run.Step)
	running := run.Unreported()
	if !running && run.Started(len(together)) {
		run.Step += len(together)
		together = document.Together(run.Step)
		changed = true
	}
	// Failed Hosts compensate before anything else happens.
	compensating := run.Compensations(document)
	// The current batch is done when no step is left, or no Host to take one.
	done := run.Batch == 0
	if run.Batch > 0 && !running {
		if len(together) == 0 {
			for _, i := range run.Pending() {
				run.Hosts[i].State = resource.WorkflowHostSucceeded
				changed = true
			}
		}
		done = len(run.Pending()) == 0 && len(compensating) == 0
		if done && run.Batch == run.LastBatch() {
			run.State, run.Reason = resource.WorkflowRunCompleted, ""
			return nil, nil, true, nil
		}
	}
	// The threshold pauses the run only once its failed Hosts have compensated.
	if len(compensating) == 0 && run.Failures >= run.FailureThreshold {
		return pause(fmt.Sprintf("%d Host(s) failed, reaching the failure threshold of %d", run.Failures, run.FailureThreshold))
	}
	if running {
		return nil, nil, changed, nil
	}

	principal, reason, err := s.actors.storedPrincipal(ctx, run.Actor.UserID, run.Actor.APITokenID, run.WorkspaceID, now)
	if err != nil {
		return nil, nil, false, err
	}
	if reason != "" {
		return pause("whoever created or last resumed the run can no longer run it: " + reason)
	}
	hostIDs := make([]resource.ID, len(run.Hosts))
	for i := range run.Hosts {
		hostIDs[i] = run.Hosts[i].Target.HostID
	}
	if missing, err := s.actors.storedMissing(ctx, principal, hostIDs, domain.PermissionRunsExecute); err != nil {
		return nil, nil, false, err
	} else if missing != "" {
		return pause("whoever created or last resumed the run can no longer run it: " + missing)
	}
	if reason, err := s.workflowApprovalReason(ctx, run, document); err != nil {
		return nil, nil, false, err
	} else if reason != "" {
		return pause(reason)
	}
	halt := func(h *workflowHalt) ([]*resource.Operation, []*resource.ConfigPolicyDecision, bool, error) {
		run.State, run.Reason = h.state, h.reason
		return nil, nil, true, nil
	}
	if len(compensating) > 0 {
		operations, stopped, err := s.startWorkflowCompensations(ctx, run, principal, compensating, now)
		if err != nil {
			return nil, nil, false, err
		}
		if stopped != nil {
			return halt(stopped)
		}
		return operations, nil, true, nil
	}
	if done {
		stopped, err := s.startWorkflowBatch(ctx, run, now)
		if err != nil {
			return nil, nil, false, err
		}
		if stopped != nil {
			return halt(stopped)
		}
		return nil, nil, true, nil
	}

	// Every approval of a parallel stage comes before any of its steps.
	approvals := 0
	delay := -1
	for _, step := range together {
		switch step.Kind {
		case resource.StepApproval:
			approvals++
			approval := run.StepApproval(step.ID)
			if approval == nil {
				run.StepApprovals = append(run.StepApprovals, resource.WorkflowStepApproval{StepID: step.ID,
					Approval: resource.OperationApproval{ExpiresAt: now.Add(s.rules.approvalTTL()).UTC()}})
				run.State, run.Reason = resource.WorkflowRunPendingApproval, "step "+step.ID+" waits for approval"
				return nil, nil, true, nil
			}
			if approval.Decision != resource.ApprovalApproved {
				return pause("step " + step.ID + " is not approved")
			}
		case resource.StepHealthCheck:
			wait := resource.DefaultRolloutGateDelaySeconds
			if step.DelaySeconds != nil {
				wait = *step.DelaySeconds
			}
			delay = max(delay, wait)
		}
	}
	if approvals == len(together) {
		run.Step += len(together) // approved once for every batch
		return nil, nil, true, nil
	}
	// The steps of a stage start together, after the longest delay of its health
	// checks.
	if delay >= 0 {
		if run.CheckAt == nil {
			at := now.Add(time.Duration(delay) * time.Second).UTC()
			run.CheckAt = &at
			return nil, nil, true, nil
		}
		if now.Before(*run.CheckAt) {
			return nil, nil, changed, nil
		}
	}
	operations, decisions, stopped, moved, err := s.startWorkflowSteps(ctx, run, principal, together, now)
	if err != nil {
		return nil, nil, false, err
	}
	if stopped != nil {
		return halt(stopped)
	}
	return operations, decisions, changed || moved, nil
}

// workflowApprovalReason says why the run's approvals, or the lack of one, no
// longer allow a step.
func (s *WorkflowStepService) workflowApprovalReason(ctx context.Context, run *resource.WorkflowRun,
	document resource.WorkflowDocument) (string, error) {
	var approvals []resource.OperationApproval
	if run.Approval != nil {
		if run.Approval.Decision != resource.ApprovalApproved {
			return "the run is not approved", nil
		}
		approvals = append(approvals, *run.Approval)
	} else if s.runService.workflowNeedsApproval(document, len(run.Hosts)) {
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

// startWorkflowBatch moves to the next batch after checking its Hosts against
// the run's rule, enforcement and every plan. A Host that fails a check is sent
// nothing and counts as failed (ADR-088 §4).
func (s *WorkflowStepService) startWorkflowBatch(ctx context.Context, run *resource.WorkflowRun, now time.Time) (*workflowHalt, error) {
	batch := run.Batch + 1
	var positions []int
	var ids []resource.ID
	for i, host := range run.Hosts {
		if host.Batch == batch && host.State == resource.WorkflowHostPending {
			positions, ids = append(positions, i), append(ids, host.Target.HostID)
		}
	}
	var matched map[resource.ID]bool
	if run.Targets != nil {
		set, err := s.targets.resolveTargets(ctx, run.WorkspaceID, *run.Targets)
		if errors.Is(err, resource.ErrHostGroupNotFound) {
			return haltPaused("a group of the run's target rule is gone"), nil
		}
		if err != nil {
			return nil, err
		}
		matched = map[resource.ID]bool{}
		for _, host := range set.Matched {
			matched[host.Metadata.ID] = true
		}
	}
	enforced, err := s.enforcedHosts(ctx, run.WorkspaceID, now)
	if err != nil {
		return nil, err
	}
	refused := map[resource.ID]string{}
	for _, planned := range run.Plans {
		opened, stopped, err := s.openWorkflowPlan(ctx, run, planned, ids)
		if err != nil || stopped != nil {
			return stopped, err
		}
		for _, id := range ids {
			if class := opened.refusal(planned, id); class != "" {
				refused[id] = class
			}
		}
	}
	confirmed := domain.WithConfirmedEnvironments(ctx, run.ConfirmedEnvironments)
	for _, i := range positions {
		id := run.Hosts[i].Target.HostID
		_, class, reason, err := s.builder.rolloutTarget(confirmed, run.WorkspaceID, run.Hosts[i].Target)
		switch {
		case err != nil:
			return nil, err
		case reason != "":
			return haltPaused("a Host is in a protected environment the run does not confirm"), nil
		case matched != nil && !matched[id]:
			refused[id] = rolloutNotMatched
		case enforced[id]:
			refused[id] = workflowEnforced
		case class != "":
			refused[id] = class
		}
	}
	run.Batch, run.Step, run.CheckAt = batch, 0, nil
	for _, i := range positions {
		if class := refused[run.Hosts[i].Target.HostID]; class != "" {
			run.Fail(i, class)
		}
	}
	return nil, nil
}

// enforcedHosts are the Hosts that an enforce assignment could change now: it
// matches them and no active window or suppression covers them.
func (s *WorkflowStepService) enforcedHosts(ctx context.Context, workspaceID domain.WorkspaceID, now time.Time) (map[resource.ID]bool, error) {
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
			set, err := s.targets.resolveTargets(ctx, workspaceID, assignment.Targets)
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
