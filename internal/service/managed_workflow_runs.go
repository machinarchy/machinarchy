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

// What people do with a workflow run (ADR-088 §4–§6). Nothing here starts a
// step: that is StepWorkflowRun.

var errNoWorkflowRuns = fmt.Errorf("%w: this server runs no workflows", domain.ErrInvalidInput)

func (s *WorkflowRunService) authorizeWorkflowRuns(principal domain.Principal, permission domain.Permission) error {
	if err := s.workflowService.authorizeWorkflows(principal, permission); err != nil {
		return err
	}
	if s.workflowRuns == nil || s.identities == nil {
		return errNoWorkflowRuns
	}
	return nil
}

func workflowRunRefused(format string, args ...any) error {
	return fmt.Errorf("%w: %s", resource.ErrWorkflowRunRefused, fmt.Sprintf(format, args...))
}

// StartWorkflowRun stores a run of one version of a workflow on fixed Hosts. It
// checks what submitting each step would check, for every Host, and sends
// nothing: the Control Manager starts the steps.
func (s *WorkflowRunService) StartWorkflowRun(ctx context.Context, principal domain.Principal, ref string,
	settings resource.WorkflowRunSettings) (*resource.WorkflowRun, error) {
	return s.startWorkflowRun(ctx, principal, ref, settings, idempotency{})
}

// authorizeWorkflowStart needs runs:execute in at least one environment;
// operationTargetsFor then needs it in the environment of every Host of the run
// (ADR-111 §4, §6).
func (s *WorkflowRunService) authorizeWorkflowStart(principal domain.Principal) error {
	if err := s.authorizeWorkflowRuns(principal, domain.PermissionOperationsRead); err != nil {
		return err
	}
	if !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return domain.ErrPermissionDenied
	}
	return nil
}

func (s *WorkflowRunService) startWorkflowRun(ctx context.Context, principal domain.Principal, ref string,
	settings resource.WorkflowRunSettings, once idempotency) (*resource.WorkflowRun, error) {
	if err := s.authorizeWorkflowStart(principal); err != nil {
		return nil, err
	}
	workflow, err := s.workflows.GetWorkflow(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	number := settings.Version
	if number == 0 {
		number = workflow.LatestVersion
	}
	version, document, err := s.workflowService.workflowDocument(ctx, principal.WorkspaceID, workflow.ID, number)
	if err != nil {
		return nil, err
	}
	if err := document.Runnable(); err != nil {
		return nil, err
	}
	// A condition that cannot be evaluated is refused now, not at its step.
	for _, step := range document.Steps() {
		if _, err := s.stepService.workflowCondition(ctx, principal.WorkspaceID, step); err != nil {
			return nil, fmt.Errorf("the condition of step %s: %w", step.ID, err)
		}
	}
	ids, err := s.workflowRunHosts(ctx, principal.WorkspaceID, settings)
	if err != nil {
		return nil, err
	}
	// Every Host must be able to take every step: the connectors of all tasks.
	connectors := []resource.ConnectorKind{resource.ConnectorSSH, resource.ConnectorAgent}
	for _, task := range document.Tasks() {
		if err := task.CheckPolicy(s.rules.policy()); err != nil {
			return nil, err
		}
		definition, err := task.Definition()
		if err != nil {
			return nil, err
		}
		connectors = slices.DeleteFunc(connectors, func(c resource.ConnectorKind) bool { return !slices.Contains(definition.Connectors, c) })
	}
	if len(connectors) == 0 {
		return nil, fmt.Errorf("%w: no connector can run every step of this workflow", domain.ErrInvalidInput)
	}
	targets, err := s.builder.operationTargetsFor(ctx, principal, ids, connectors...)
	if err != nil {
		return nil, err
	}
	now := s.rules.now()
	run, err := resource.NewWorkflowRun(version, targets, settings,
		resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}, domain.ConfirmedEnvironments(ctx), now)
	if err != nil {
		return nil, err
	}
	if run.Plans, err = s.stepService.workflowRunPlans(ctx, principal, document, settings, targets); err != nil {
		return nil, err
	}
	if err := s.gate.enforceWorkflowStart(ctx, principal, run); err != nil {
		return nil, err
	}
	if s.workflowNeedsApproval(document, len(run.Hosts)) {
		if err := run.RequireApproval(now.Add(s.rules.approvalTTL())); err != nil {
			return nil, err
		}
	}
	run.IdempotencyKey, run.RequestFingerprint = once.key, once.fingerprint
	if err := s.workflowRuns.CreateWorkflowRun(ctx, run); err != nil {
		return nil, s.nameBusyRun(ctx, principal, err)
	}
	return run, nil
}

// workflowNeedsApproval reports whether a run of the document over hosts waits
// for a second person before its first step: the policy holds for one of its
// tasks, or for an apply. It counts the Hosts of the whole run, so batches never
// avoid approval.
func (s *WorkflowRunService) workflowNeedsApproval(document resource.WorkflowDocument, hosts int) bool {
	tasks := document.Tasks()
	if slices.ContainsFunc(document.Steps(), func(step resource.WorkflowStep) bool { return step.Kind == resource.StepApply }) {
		tasks = append(tasks, resource.TaskSpec{Name: agentv1.TaskConfigApply})
	}
	return slices.ContainsFunc(tasks, func(t resource.TaskSpec) bool { return t.NeedsApproval(s.rules.approval, hosts) })
}

// workflowRunHosts returns the Hosts the settings name, in the order the
// batches take them.
func (s *WorkflowRunService) workflowRunHosts(ctx context.Context, workspaceID domain.WorkspaceID, settings resource.WorkflowRunSettings) ([]resource.ID, error) {
	if (len(settings.HostIDs) > 0) == (settings.Targets != nil) {
		return nil, fmt.Errorf("%w: name the Hosts or give a target rule", domain.ErrInvalidInput)
	}
	if settings.Targets == nil {
		seen := map[resource.ID]bool{}
		for _, id := range settings.HostIDs {
			if seen[id] || len(seen) >= resource.MaxWorkflowRunHosts {
				return nil, fmt.Errorf("%w: a run names 1 to %d different Hosts", domain.ErrInvalidInput, resource.MaxWorkflowRunHosts)
			}
			seen[id] = true
		}
		return settings.HostIDs, nil
	}
	if err := settings.Targets.Validate(); err != nil {
		return nil, err
	}
	set, err := s.targets.resolveTargets(ctx, workspaceID, *settings.Targets)
	if err != nil {
		return nil, err
	}
	if len(set.Matched) == 0 {
		return nil, fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)
	}
	ids := make([]resource.ID, len(set.Matched))
	for i, host := range set.Matched {
		ids[i] = host.Metadata.ID
	}
	return ids, nil
}

// workflowDocument reads one version and what it declares.
func (s *WorkflowService) workflowDocument(ctx context.Context, workspaceID domain.WorkspaceID, workflowID resource.ID,
	number uint64) (*resource.WorkflowVersion, resource.WorkflowDocument, error) {
	version, err := s.workflows.GetWorkflowVersion(ctx, workspaceID, workflowID, number)
	if err != nil {
		return nil, resource.WorkflowDocument{}, err
	}
	parsed, err := resource.ParseWorkflowDocument(version.Document)
	if err != nil {
		return nil, resource.WorkflowDocument{}, fmt.Errorf("read a stored workflow version: %w", err)
	}
	version.SHA256 = parsed.SHA256
	return version, parsed.Document, nil
}

// GetWorkflowRun reads a run. It holds no arguments.
func (s *WorkflowRunService) GetWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
	if err := s.authorizeWorkflowRuns(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	return s.workflowRuns.GetWorkflowRun(ctx, principal.WorkspaceID, id)
}

// PauseWorkflowRun stops a running run from starting further steps. Operations
// already created go on.
func (s *WorkflowRunService) PauseWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
	return s.changeWorkflowRun(ctx, principal, id, domain.PermissionRunsExecute, true, func(r *resource.WorkflowRun, _ time.Time) error {
		if r.State != resource.WorkflowRunRunning {
			return workflowRunRefused("it is %s, not running", r.State)
		}
		r.State, r.Reason = resource.WorkflowRunPaused, "paused on request"
		return nil
	})
}

// AbortWorkflowRun ends a run, also one that waits for approval. Operations
// already created are not cancelled.
func (s *WorkflowRunService) AbortWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
	return s.changeWorkflowRun(ctx, principal, id, domain.PermissionRunsExecute, true, func(r *resource.WorkflowRun, _ time.Time) error {
		if r.State.Final() {
			return workflowRunRefused("it is already %s", r.State)
		}
		r.State, r.Reason = resource.WorkflowRunAborted, "aborted on request"
		return nil
	})
}

// ResumeWorkflowRun lets a paused run go on from where it stopped, with a new
// failure count, acting for the caller from now on. The caller confirms the
// protected environments of the Hosts with steps, or compensation, left.
func (s *WorkflowRunService) ResumeWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
	return s.changeWorkflowRun(ctx, principal, id, domain.PermissionRunsExecute, false, func(r *resource.WorkflowRun, now time.Time) error {
		if r.State != resource.WorkflowRunPaused {
			return workflowRunRefused("it is %s, not paused", r.State)
		}
		if !now.Before(r.ExpiresAt) {
			return workflowRunRefused("it is older than its lifetime; start a new one")
		}
		_, document, err := s.workflowService.workflowDocument(ctx, r.WorkspaceID, r.WorkflowID, r.Version)
		if err != nil {
			return err
		}
		compensating := r.Compensations(document)
		var environments []int
		var left []resource.ID
		for i, host := range r.Hosts {
			if host.State != resource.WorkflowHostPending &&
				!slices.ContainsFunc(compensating, func(c resource.WorkflowCompensation) bool { return c.Host == i }) {
				continue
			}
			left = append(left, host.Target.HostID)
			current, err := s.hosts.GetHost(ctx, r.WorkspaceID, host.Target.HostID)
			if errors.Is(err, resource.ErrHostNotFound) {
				continue // left to the step
			}
			if err != nil {
				return err
			}
			environments = append(environments, current.Metadata.EnvironmentID)
		}
		// Having started the run is not enough to resume it (ADR-112 §3).
		if err := requireStopWork(ctx, s.scope.environments, s.hosts, principal, false, left, domain.PermissionRunsExecute); err != nil {
			return err
		}
		if err := s.scope.guardEnvironments(ctx, r.WorkspaceID, environments...); err != nil {
			return err
		}
		r.State, r.Reason, r.Failures = resource.WorkflowRunRunning, "", 0
		r.Actor = resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
		r.ConfirmedEnvironments = slices.Clone(domain.ConfirmedEnvironments(ctx))
		return nil
	})
}

// ApproveWorkflowRun accepts what a run waits for. The caller names it: stepID
// is "" for the approval before the first step, so that a decision about one
// never covers another.
func (s *WorkflowRunService) ApproveWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID, stepID string) (*resource.WorkflowRun, error) {
	spent := false
	return s.changeWorkflowRun(ctx, principal, id, domain.PermissionRunsApprove, false, func(r *resource.WorkflowRun, now time.Time) error {
		approval, err := waitingRunApproval(r, stepID, now)
		if err != nil {
			return err
		}
		note, err := s.approvers.mayRelease(ctx, principal, now, resource.ErrSelfApproval, r.CreatedByUserID, r.Actor.UserID)
		if err != nil {
			return err
		}
		if !now.Before(r.ExpiresAt) {
			return workflowRunRefused("it is older than its lifetime; start a new one")
		}
		if err := s.approvers.spendConfirmation(ctx, principal, note, &spent); err != nil {
			return err
		}
		approval.Release(principal.UserID, now, note)
		r.State, r.Reason = resource.WorkflowRunRunning, ""
		return nil
	})
}

// RejectWorkflowRun ends a run that waits for approval.
func (s *WorkflowRunService) RejectWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID, stepID string) (*resource.WorkflowRun, error) {
	return s.changeWorkflowRun(ctx, principal, id, domain.PermissionRunsApprove, false, func(r *resource.WorkflowRun, now time.Time) error {
		approval, err := waitingRunApproval(r, stepID, now)
		if err != nil {
			return err
		}
		if principal.UserID == r.Actor.UserID || principal.UserID == r.CreatedByUserID {
			return resource.ErrSelfApproval
		}
		approval.Decision, approval.DecidedByUserID, approval.DecidedAt = resource.ApprovalRejected, principal.UserID, &now
		r.State, r.Reason = resource.WorkflowRunAborted, "the run was rejected"
		return nil
	})
}

// waitingRunApproval returns what the run waits for, when it is stepID. Neither
// whoever created the run nor whoever last resumed it may decide it, except the
// only owner, who may confirm it.
func waitingRunApproval(r *resource.WorkflowRun, stepID string, now time.Time) (*resource.OperationApproval, error) {
	approval, waiting := r.WaitingApproval()
	if approval == nil {
		return nil, resource.ErrNotPendingApproval
	}
	if stepID != waiting {
		return nil, workflowRunRefused("it waits for another approval")
	}
	if !now.Before(approval.ExpiresAt) {
		return nil, resource.ErrApprovalExpired
	}
	return approval, nil
}

// changeWorkflowRun authorizes, then writes what change did against the
// revision it read, trying again when the controller wrote in between. A change
// that needs runs:execute is judged by the hosts of the run as they are now; the
// person who started the run may also pause or abort it (byStarter, ADR-112 §3).
// Approving and rejecting stay with the workspace role.
func (s *WorkflowRunService) changeWorkflowRun(ctx context.Context, principal domain.Principal, id resource.ID, permission domain.Permission, byStarter bool,
	change func(*resource.WorkflowRun, time.Time) error) (*resource.WorkflowRun, error) {
	byEnvironment := permission == domain.PermissionRunsExecute
	if byEnvironment {
		// Runs:execute in at least one environment; the hosts of the run decide below.
		if err := s.authorizeWorkflowRuns(principal, domain.PermissionOperationsRead); err != nil {
			return nil, err
		}
		if !principal.AllowsSomewhere(permission) {
			return nil, domain.ErrPermissionDenied
		}
	} else if err := s.authorizeWorkflowRuns(principal, permission); err != nil {
		return nil, err
	}
	var err error
	for range 5 {
		var run *resource.WorkflowRun
		if run, err = s.workflowRuns.GetWorkflowRun(ctx, principal.WorkspaceID, id); err != nil {
			return nil, err
		}
		if byEnvironment && byStarter {
			if err = s.requireRunControl(ctx, principal, run); err != nil {
				return nil, err
			}
		}
		now := s.rules.now()
		if err = change(run, now); err != nil {
			return nil, err
		}
		run.UpdatedAt = now
		if err = s.workflowRuns.CommitWorkflowRun(ctx, run, nil); err == nil {
			return run, nil
		}
		if !errors.Is(err, resource.ErrConflict) {
			return nil, err
		}
	}
	return nil, err
}

// requireRunControl is the check for pausing or aborting a run by the hosts it
// has now (ADR-112 §3): whoever started it may, otherwise runs:execute is needed
// in the environment of every host that still exists. Resuming has its own check.
func (s *WorkflowRunService) requireRunControl(ctx context.Context, principal domain.Principal, run *resource.WorkflowRun) error {
	hostIDs := make([]resource.ID, len(run.Hosts))
	for i, host := range run.Hosts {
		hostIDs[i] = host.Target.HostID
	}
	started := principal.UserID == run.CreatedByUserID
	return requireStopWork(ctx, s.scope.environments, s.hosts, principal, started, hostIDs, domain.PermissionRunsExecute)
}
