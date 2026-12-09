package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Firing a schedule (ADR-073 §3–§7). The schedule's principal is rebuilt from
// storage and the Operation passes the checks of a submission as they are now.

// ScheduleIdentities is where a schedule's principal is rebuilt from.
type ScheduleIdentities interface {
	GetWorkspaceRole(ctx context.Context, userID, workspaceID int) (domain.Role, error)
	ListAPITokens(ctx context.Context, userID, workspaceID int) ([]domain.APIToken, error)
}

// UseScheduleIdentities lets this service fire schedules.
func (s *ManagedResourceService) UseScheduleIdentities(identities ScheduleIdentities) {
	s.identities = identities
}

// schedulerSource is the audit source of everything the scheduler writes.
const schedulerSource = "scheduler"

var (
	errScheduleNoTargets      = errors.New("the target rule matches no hosts")
	errScheduleTooManyTargets = errors.New("the target rule matches more hosts than maxTargets")
)

// schedulePrincipal rebuilds who the schedule runs as. A non-empty reason
// says why that principal may no longer run anything.
func (s *ManagedResourceService) schedulePrincipal(ctx context.Context, schedule *resource.Schedule, now time.Time) (domain.Principal, string, error) {
	return s.storedPrincipal(ctx, schedule.RunsAs.UserID, schedule.RunsAs.APITokenID, schedule.WorkspaceID, now)
}

// storedPrincipal rebuilds a member, or an API token of a member, from storage
// as a stored actor (a schedule, an enforce assignment) acts. A non-empty
// reason says why that principal may no longer run anything.
func (s *ManagedResourceService) storedPrincipal(ctx context.Context, userID, apiTokenID, workspaceID int, now time.Time) (domain.Principal, string, error) {
	principal := domain.Principal{UserID: userID, APITokenID: apiTokenID, WorkspaceID: workspaceID}
	role, err := s.identities.GetWorkspaceRole(ctx, principal.UserID, principal.WorkspaceID)
	if errors.Is(err, domain.ErrMembershipNotFound) {
		return principal, "member_removed", nil
	}
	if err != nil {
		return principal, "", fmt.Errorf("read the schedule's membership: %w", err)
	}
	if principal.APITokenID != 0 {
		tokens, err := s.identities.ListAPITokens(ctx, principal.UserID, principal.WorkspaceID)
		if err != nil {
			return principal, "", fmt.Errorf("read the schedule's API token: %w", err)
		}
		var token *domain.APIToken
		for i := range tokens {
			if tokens[i].ID == principal.APITokenID {
				token = &tokens[i]
			}
		}
		switch {
		case token == nil:
			return principal, "token_deleted", nil
		case token.RevokedAt != nil:
			return principal, "token_revoked", nil
		case token.ExpiresAt == nil || !token.ExpiresAt.After(now):
			return principal, "token_expired", nil
		}
		role = domain.EffectiveRole(token.Role, role)
	}
	if !role.Allows(domain.PermissionRunsExecute) {
		return principal, "permission_lost", nil
	}
	principal.Role = role
	return principal, "", nil
}

// scheduleOperation builds the Operation of a firing as a submission would,
// with only the schedule's stored confirmation of protected environments.
func (s *ManagedResourceService) scheduleOperation(ctx context.Context, principal domain.Principal, spec resource.ScheduleSpec) (*resource.Operation, error) {
	ids := spec.HostIDs
	if spec.Targets != nil {
		set, err := s.resolveTargets(ctx, principal.WorkspaceID, *spec.Targets)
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
	return s.newOperation(ctx, principal, ids, TaskRequest{Task: spec.Task, Concurrency: spec.Concurrency, Retry: spec.Retry})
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
func (s *ManagedResourceService) FireSchedule(ctx context.Context, workspaceID int, id resource.ID, now time.Time) (*resource.ScheduleFiring, error) {
	repository, ok := s.schedules.(resource.ScheduleFiringRepository)
	if !ok || s.identities == nil {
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
	} else if err := s.decideFiring(ctx, repository, schedule, &commit, now); err != nil {
		return nil, err
	}
	err = repository.CommitFiring(domain.WithAuditActor(ctx, domain.AuditActor{Source: schedulerSource}), schedule, commit)
	if errors.Is(err, resource.ErrConflict) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &commit.Firing, nil
}

// decideFiring fills in the outcome of the due time commit.Firing names.
func (s *ManagedResourceService) decideFiring(ctx context.Context, repository resource.ScheduleFiringRepository,
	schedule *resource.Schedule, commit *resource.FiringCommit, now time.Time) error {
	principal, reason, err := s.schedulePrincipal(ctx, schedule, now)
	if err != nil {
		return err
	}
	if reason != "" {
		commit.Firing.Outcome, commit.Firing.Reason, commit.Next = resource.FiringSuspended, reason, nil
		return nil
	}
	unfinished, err := repository.ScheduleHasUnfinishedOperation(ctx, schedule.WorkspaceID, schedule.ID)
	if err != nil {
		return err
	}
	if unfinished {
		commit.Firing.Outcome, commit.Firing.Reason = resource.FiringSkipped, "previous_unfinished"
		return nil
	}
	operation, err := s.scheduleOperation(ctx, principal, schedule.Spec)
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
