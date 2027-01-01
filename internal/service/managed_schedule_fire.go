package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Firing a schedule (ADR-073 §3–§7). The schedule's principal is rebuilt from
// storage and the Operation passes the checks of a submission as they are now.

// ScheduleIdentities is where a schedule's principal is rebuilt from.
type ScheduleIdentities interface {
	GetWorkspaceRole(ctx context.Context, userID int, workspaceID domain.WorkspaceID) (domain.Role, error)
	GetAPIToken(ctx context.Context, id, userID int, workspaceID domain.WorkspaceID) (*domain.APIToken, error)
}

// schedulerSource is the audit source of everything the scheduler writes.
const schedulerSource = "scheduler"

var (
	errScheduleNoTargets      = errors.New("the target rule matches no hosts")
	errScheduleTooManyTargets = errors.New("the target rule matches more hosts than maxTargets")
)

// schedulePrincipal rebuilds who the schedule runs as. A non-empty reason
// says why that principal may no longer run anything.
func (s *ScheduleService) schedulePrincipal(ctx context.Context, schedule *resource.Schedule, now time.Time) (domain.Principal, string, error) {
	return s.actors.storedPrincipal(ctx, schedule.RunsAs.UserID, schedule.RunsAs.APITokenID, schedule.WorkspaceID, now)
}

// storedPrincipal rebuilds a member, or an API token of a member, from storage
// as a stored actor (a schedule, an enforce assignment) acts. A non-empty
// reason says why that principal may no longer run anything.
func (s *actorDirectory) storedPrincipal(ctx context.Context, userID, apiTokenID int, workspaceID domain.WorkspaceID, now time.Time) (domain.Principal, string, error) {
	principal := domain.Principal{UserID: userID, APITokenID: apiTokenID, WorkspaceID: workspaceID}
	role, err := s.identities.GetWorkspaceRole(ctx, principal.UserID, principal.WorkspaceID)
	if errors.Is(err, domain.ErrMembershipNotFound) {
		return principal, domain.AuditReasonMemberRemoved, nil
	}
	if err != nil {
		return principal, "", fmt.Errorf("read the schedule's membership: %w", err)
	}
	var token *domain.APIToken
	if principal.APITokenID != 0 {
		token, err = s.identities.GetAPIToken(ctx, principal.APITokenID, principal.UserID, principal.WorkspaceID)
		switch {
		case errors.Is(err, domain.ErrAPITokenNotFound):
			return principal, "token_deleted", nil
		case err != nil:
			return principal, "", fmt.Errorf("read the schedule's API token: %w", err)
		case token.RevokedAt != nil:
			return principal, "token_revoked", nil
		case token.ExpiresAt == nil || !token.ExpiresAt.After(now):
			return principal, "token_expired", nil
		}
	}
	// A member's environment roles are read now, so a lowered or cleared role
	// pauses what they saved (ADR-111 §6). An owner holds every role.
	var environmentRoles map[int]domain.Role
	if role != domain.RoleOwner && s.memberRoles != nil {
		if environmentRoles, err = s.memberRoles.MemberEnvironmentRoles(ctx, principal.WorkspaceID, principal.UserID); err != nil {
			return principal, "", fmt.Errorf("read the stored member's environment roles: %w", err)
		}
	}
	if token == nil {
		principal.Role, principal.EnvironmentRoles = role, environmentRoles
	} else {
		// The limits of the token are those of its requests (ADR-111 §5).
		principal.Role, principal.TokenOnly = domain.EffectiveRole(token.Role, role), token.Only
		if token.EnvironmentScoped {
			principal.TokenEnvironments = domain.TokenScope(token.Environments, principal.Role, role, environmentRoles)
		}
	}
	if !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		principal.Role = ""
		return principal, "permission_lost", nil
	}
	return principal, "", nil
}

// storedMissing says, as a pause reason, in which environments of hostIDs a
// stored actor lacks any of permissions; empty when it holds them all. Hosts
// that are gone are left to the checks that find them missing.
func (s *actorDirectory) storedMissing(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, permissions ...domain.Permission) (string, error) {
	needed := principal.Scoped() // its workspace role says nothing about one environment
	for _, permission := range permissions {
		needed = needed || !principal.Role.Allows(permission)
	}
	if !needed || s.hosts == nil {
		return "", nil // a member's environment role only raises: nothing can be missing
	}
	environmentIDs := make([]int, 0, len(hostIDs))
	for _, id := range hostIDs {
		host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
		if errors.Is(err, resource.ErrHostNotFound) {
			continue
		}
		if err != nil {
			return "", err
		}
		environmentIDs = append(environmentIDs, host.Metadata.EnvironmentID)
	}
	for _, permission := range permissions {
		err := requireInEnvironments(ctx, s.environments, principal, permission, environmentIDs...)
		var missing *domain.EnvironmentRoleError
		if errors.As(err, &missing) {
			return fmt.Sprintf("permission_lost: %s is missing in %s", permission, strings.Join(missing.Names, ", ")), nil
		}
		if err != nil {
			return "", err
		}
	}
	return "", nil
}

// scheduleOperation builds the Operation of a firing as a submission would,
// with only the schedule's stored confirmation of protected environments.
func (s *ScheduleService) scheduleOperation(ctx context.Context, principal domain.Principal, spec resource.ScheduleSpec) (*resource.Operation, error) {
	ids := spec.HostIDs
	if spec.Targets != nil {
		set, err := s.targets.resolveTargets(ctx, principal.WorkspaceID, *spec.Targets)
		if err != nil {
			return nil, err
		}
		switch {
		case len(set.Matched) == 0:
			return nil, errScheduleNoTargets
		case len(set.Matched) > spec.MaxTargets:
			return nil, errScheduleTooManyTargets
		}
		ids = make([]resource.ID, len(set.Matched))
		for i, host := range set.Matched {
			ids[i] = host.Metadata.ID
		}
	}
	ctx = domain.WithConfirmedEnvironments(ctx, spec.ConfirmEnvironment)
	return s.builder.newOperation(ctx, principal, ids, TaskRequest{Task: spec.Task, Concurrency: spec.Concurrency, Retry: spec.Retry})
}

// firingRefusal names the check that refused a firing. It is empty for any
// other error, which is retried.
func firingRefusal(err error) string {
	var protected *domain.ProtectedEnvironmentError
	switch {
	case errors.Is(err, errScheduleNoTargets):
		return "no_targets"
	case errors.Is(err, errScheduleTooManyTargets):
		return "too_many_targets"
	case errors.Is(err, domain.ErrExecutionNotAllowed):
		return "execution_not_allowed"
	case errors.As(err, &protected):
		return "protected_environment"
	case errors.Is(err, resource.ErrHostGroupNotFound):
		return "group_not_found"
	case errors.Is(err, resource.ErrAccessProfileNotFound):
		return "access_profile_unavailable"
	case errors.Is(err, resource.ErrHostNotFound), errors.Is(err, resource.ErrInvalidResource):
		return "host_unavailable"
	case errors.Is(err, domain.ErrInvalidInput):
		return "invalid_definition"
	default:
		return ""
	}
}

// FireSchedule handles a schedule that is due at now. It returns nil when
// there was nothing to do, including when someone else wrote the schedule
// first. On an error nothing is written, so a later call tries again while the
// starting deadline allows.
func (s *ScheduleService) FireSchedule(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.ScheduleFiring, error) {
	if s.schedules == nil || s.identities == nil {
		return nil, errors.New("this service cannot fire schedules")
	}
	schedule, err := s.schedules.GetSchedule(ctx, workspaceID, string(id))
	if errors.Is(err, resource.ErrScheduleNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !schedule.Enabled || schedule.Status.NextFireAt == nil || schedule.Status.NextFireAt.After(now) {
		return nil, nil
	}
	due, err := schedule.Spec.Timetable.Due(*schedule.Status.NextFireAt, now)
	if err != nil {
		return nil, err
	}
	commit := resource.FiringCommit{Next: &due.Next, Missed: due.Missed, MissedMore: due.MissedMore, At: now.UTC(),
		Firing: resource.ScheduleFiring{ScheduledFor: due.Fire}}
	if due.Fire.IsZero() {
		commit.Firing = resource.ScheduleFiring{ScheduledFor: *schedule.Status.NextFireAt, Outcome: resource.FiringMissed, Reason: "starting_deadline"}
	} else if err := s.decideFiring(ctx, schedule, &commit, now); err != nil {
		return nil, err
	}
	err = s.schedules.CommitFiring(domain.WithAuditActor(ctx, domain.AuditActor{Source: schedulerSource}), schedule, commit)
	if errors.Is(err, resource.ErrConflict) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &commit.Firing, nil
}

// decideFiring fills in the outcome of the due time commit.Firing names.
func (s *ScheduleService) decideFiring(ctx context.Context,
	schedule *resource.Schedule, commit *resource.FiringCommit, now time.Time) error {
	principal, reason, err := s.schedulePrincipal(ctx, schedule, now)
	if err != nil {
		return err
	}
	if reason != "" {
		commit.Firing.Outcome, commit.Firing.Reason, commit.Next = resource.FiringSuspended, reason, nil
		return nil
	}
	unfinished, err := s.schedules.ScheduleHasUnfinishedOperation(ctx, schedule.WorkspaceID, schedule.ID)
	if err != nil {
		return err
	}
	if unfinished {
		commit.Firing.Outcome, commit.Firing.Reason = resource.FiringSkipped, "previous_unfinished"
		return nil
	}
	operation, err := s.scheduleOperation(ctx, principal, schedule.Spec)
	var missing *domain.EnvironmentRoleError
	if errors.As(err, &missing) {
		// The saver's role no longer covers every host: pause until saved again.
		commit.Firing.Outcome, commit.Next = resource.FiringSuspended, nil
		commit.Firing.Reason = fmt.Sprintf("permission_lost: %s is missing in %s", missing.Permission, strings.Join(missing.Names, ", "))
		return nil
	}
	if err != nil {
		if reason = firingRefusal(err); reason == "" {
			return err
		}
		commit.Firing.Outcome, commit.Firing.Reason = resource.FiringRefused, reason
		return nil
	}
	scheduledFor := commit.Firing.ScheduledFor
	operation.ScheduleID, operation.ScheduledFor = schedule.ID, &scheduledFor
	commit.Operation = operation
	commit.OperationActor = domain.AuditActor{UserID: principal.UserID, APITokenID: principal.APITokenID, Source: schedulerSource}
	commit.Firing.Outcome, commit.Firing.OperationID = resource.FiringFired, operation.ID
	return nil
}
