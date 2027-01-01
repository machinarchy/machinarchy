package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Somebody who may not run a command can ask an owner for it (ADR-139). The
// request is a run that waits, and nothing of it starts without an approval.

// MaySubmit is the first check of every submission, before anything of the
// request is looked at: the right to run somewhere, or to ask for this.
func (s *runRules) MaySubmit(principal domain.Principal, request TaskRequest, template bool) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return domain.ErrPermissionDenied
	}
	if principal.AllowsSomewhere(domain.PermissionRunsExecute) || (!template && s.asksAnOwner(principal, request)) {
		return nil
	}
	return s.notGranted(principal, request, template, domain.ErrPermissionDenied)
}

// asksAnOwner reports whether request is one that principal may make without
// the right to run it: a person who asks by choice, for a command.
func (s *runRules) asksAnOwner(principal domain.Principal, request TaskRequest) bool {
	return request.AskApproval && request.Task.Name == resource.TaskExecRun && s.approval.MayRequestRuns(principal)
}

// notGranted adds to a missing right what the person can do instead. Every
// other error, and every caller who cannot ask, gets err as it is.
func (s *runRules) notGranted(principal domain.Principal, request TaskRequest, template bool, err error) error {
	if !errors.Is(err, domain.ErrPermissionDenied) || !s.approval.MayRequestRuns(principal) {
		return err
	}
	switch {
	case template || request.Task.Name != resource.TaskExecRun:
		return &domain.RunNotGrantedError{Err: err, WayOut: "only a command can be asked for, without a template"}
	case !request.AskApproval:
		return &domain.RunNotGrantedError{Err: err, WayOut: "ask an owner to start it: askApproval, or --ask-approval in the CLI"}
	}
	return err
}

// refusedCommand is what the execution policy says to somebody who may run
// nothing: an answer for this command, and no list of what is allowed.
func refusedCommand(principal domain.Principal, err error) error {
	if !errors.Is(err, domain.ErrExecutionNotAllowed) || principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return err
	}
	return fmt.Errorf("%w: this server does not allow this command, so an owner could not start it either", domain.ErrExecutionNotAllowed)
}

// targetCaller is for whom the targets of a run are read.
type targetCaller struct {
	principal domain.Principal
	// asks lets the right be missing; missing then names the environments.
	asks    bool
	missing []string
}

// requireRun needs runs:execute in every environment, or notes where it is
// missing when the caller asks an owner. One is enough: a run is not split
// (ADR-139 §4).
func (c *targetCaller) requireRun(ctx context.Context, environments EnvironmentNames, environmentIDs []int) error {
	err := requireInEnvironments(ctx, environments, c.principal, domain.PermissionRunsExecute, environmentIDs...)
	var role *domain.EnvironmentRoleError
	if c.asks && errors.As(err, &role) {
		c.missing = role.Names
		return nil
	}
	return err
}

// ownRequest reports whether op is a run that principal, signed in, asked an
// owner for.
func ownRequest(principal domain.Principal, op *resource.Operation) bool {
	return op.Requested && principal.APITokenID == 0 && op.CreatedBy.APITokenID == 0 && principal.UserID > 0 &&
		op.CreatedBy.UserID == principal.UserID
}

// requestAsAuthor is op for whoever asked for it and may not see its output:
// what they wrote, and that they asked. The rules that would hold it too name
// programs, and are not for them.
func requestAsAuthor(op *resource.Operation) *resource.Operation {
	shown := redactOperation(op)
	shown.Spec.Task, shown.Spec.Reason = op.Spec.Task, op.Spec.Reason
	return shown
}

// authorNow is where the author of a waiting run may not run commands.
type authorNow struct {
	// gone: they are no longer a member.
	gone bool
	// owner: they hold what a task for owners needs.
	owner bool
	// missing names the environments of the run's hosts, as they are now.
	missing []string
}

// authorOf works out what the author of op may do now (ADR-139 §5, §6): their
// role, or the limits of the API token that started it. A token that is revoked
// or expired may run nowhere. A Host that is gone adds nothing.
func (s *actorDirectory) authorOf(ctx context.Context, op *resource.Operation, now time.Time) (authorNow, error) {
	if s.identities == nil || s.hosts == nil {
		return authorNow{}, errors.New("this server cannot check who started a run")
	}
	principal, reason, err := s.storedPrincipal(ctx, op.CreatedBy.UserID, op.CreatedBy.APITokenID, op.WorkspaceID, now)
	if err != nil {
		return authorNow{}, err
	}
	author := authorNow{gone: reason == domain.AuditReasonMemberRemoved}
	if reason != "" {
		// Nobody, in the same workspace: no role, no environment.
		principal = domain.Principal{WorkspaceID: op.WorkspaceID}
	}
	author.owner = principal.Role.Allows(domain.PermissionRunsElevate)
	environmentIDs, err := s.hostEnvironments(ctx, op.WorkspaceID, targetHosts(op))
	if err != nil {
		return authorNow{}, err
	}
	err = requireInEnvironments(ctx, s.environments, principal, domain.PermissionRunsExecute, environmentIDs...)
	var role *domain.EnvironmentRoleError
	if errors.As(err, &role) {
		author.missing, err = role.Names, nil
	}
	return author, err
}

// withRoleReason is a waiting run as an owner reads it: where its author may not
// run commands now stands above the other reasons. op itself is not changed.
func (s *actorDirectory) withRoleReason(ctx context.Context, principal domain.Principal, op *resource.Operation, now time.Time) (*resource.Operation, error) {
	if op.Status.State != resource.OperationPendingApproval || !principal.Role.Allows(domain.PermissionRunsApprove) {
		return op, nil
	}
	author, err := s.authorOf(ctx, op, now)
	if err != nil || len(author.missing) == 0 {
		return op, err
	}
	shown := *op
	shown.Spec.ApprovalReasons = append([]resource.ApprovalReason{{Code: resource.ApprovalForRole, Environments: author.missing}}, op.Spec.ApprovalReasons...)
	return &shown, nil
}

// checkAuthor is the check at the approval: is the author still a member, and
// was the owner told where they may not run commands (told)? The approval then
// takes the place of the missing right. Only a config apply is stricter and
// checked by checkApplyApproval; the plan before it is a run like any other.
func (s *actorDirectory) checkAuthor(ctx context.Context, op *resource.Operation, told []string, now time.Time) error {
	author, err := s.authorOf(ctx, op, now)
	if err != nil {
		return err
	}
	if author.gone {
		return resource.ErrAuthorGone
	}
	definition, err := op.Spec.Task.Definition()
	if err != nil {
		return err
	}
	if definition.OwnerOnly && !author.owner {
		return resource.ErrAuthorNotOwner
	}
	if op.Spec.Task.Name != agentv1.TaskConfigApply {
		untold := slices.DeleteFunc(slices.Clone(author.missing), func(name string) bool { return slices.Contains(told, name) })
		if len(untold) > 0 {
			return fmt.Errorf("%w in %s; nothing was started: read the run again, then decide", resource.ErrAuthorRoleMissing, strings.Join(untold, ", "))
		}
	}
	op.RoleMissingIn = author.missing
	return nil
}

// cancelWithoutAuthor ends a run that nobody can answer for any more.
func cancelWithoutAuthor(ctx context.Context, operations resource.ApplicationOperationStore, op *resource.Operation, now time.Time) error {
	expected := op.Revision
	if err := op.RequestCancel(now); err != nil {
		return err
	}
	err := operations.UpdateOperation(domain.WithAuditActor(context.WithoutCancel(ctx), domain.AuditActor{Source: "system"}), op, expected)
	if err != nil && !errors.Is(err, resource.ErrConflict) {
		return err
	}
	return resource.ErrAuthorGone
}

// forecastRequest is the forecast for somebody who can only ask: whether the
// command is allowed, that an owner decides and how long it waits. It names no
// rule (ADR-139 §7).
func (s *operationBuilder) forecastRequest(ctx context.Context, principal domain.Principal, missing []string, task resource.TaskSpec) (*resource.RunForecast, error) {
	task, _, err := checkTask(task)
	if err != nil {
		return nil, err
	}
	err = refusedCommand(principal, task.CheckPolicy(s.rules.policy()))
	if err == nil {
		err = domain.CheckRunRequest(task.Argv())
	}
	if errors.Is(err, domain.ErrExecutionNotAllowed) || errors.Is(err, domain.ErrInvalidInput) {
		return &resource.RunForecast{Refusal: err.Error()}, nil
	}
	if err != nil {
		return nil, err
	}
	approver, err := s.approvers.whoCanApprove(ctx, principal, s.rules.now().Add(s.rules.approvalTTL()))
	if err != nil {
		return nil, err
	}
	return &resource.RunForecast{Allowed: true, NeedsApproval: true, Approver: approver, WaitSeconds: int(s.rules.approvalTTL().Seconds()),
		Reasons: []resource.ApprovalReason{{Code: resource.ApprovalForRole, Environments: missing}}}, nil
}

// requireNamed needs runs:execute on the hosts that a submission names, before
// anything else of it is looked up. A host that is not there, and a token that is
// limited to some environments, are left to the submission.
func (s *targetResolver) requireNamed(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, rule *domain.TargetRule) error {
	if principal.Scoped() || principal.Role.Allows(domain.PermissionRunsExecute) {
		return nil
	}
	var environmentIDs []int
	switch {
	case len(hostIDs) > 0:
		found, err := s.hosts.HostEnvironments(ctx, principal.WorkspaceID, hostIDs)
		if err != nil {
			return err
		}
		environmentIDs = presentEnvironments(found, hostIDs)
	case rule != nil:
		set, err := s.resolveTargetsFor(ctx, principal, *rule)
		if err != nil {
			return err
		}
		for _, host := range set.Matched {
			environmentIDs = append(environmentIDs, host.Metadata.EnvironmentID)
		}
	}
	return requireInEnvironments(ctx, s.environments, principal, domain.PermissionRunsExecute, environmentIDs...)
}
