package service

import (
	"context"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Schedules (ADR-073 §5): reading needs operations:read, every write
// runs:execute. A schedule runs as whoever last created, changed or enabled
// it. Firing is in managed_schedule_fire.go.

var errNoSchedules = fmt.Errorf("%w: this server stores no schedules", domain.ErrInvalidInput)

// scheduleWriter authorizes a write before anything else, so a caller without
// permission learns nothing about schedules. runs:execute is needed in at
// least one environment here and in every environment the schedule's hosts are
// in when it is checked (ADR-111 §6).
func (s *ScheduleService) scheduleWriter(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return domain.ErrPermissionDenied
	}
	if s.schedules == nil {
		return errNoSchedules
	}
	return nil
}

func actorOf(principal domain.Principal) resource.ActorRef {
	return resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
}

// checkSchedule refuses a definition that could not be submitted now: the
// execution policy, the targets as they resolve now, their Access Profiles and
// the confirmation of protected environments. spec must be normalized. Each
// firing checks all of this again.
func (s *ScheduleService) checkSchedule(ctx context.Context, principal domain.Principal, spec resource.ScheduleSpec, expectTargetsHash string) error {
	if spec.Targets == nil && expectTargetsHash != "" {
		return fmt.Errorf("%w: expectTargetsHash requires targets", domain.ErrInvalidInput)
	}
	definition, err := spec.Task.Definition()
	if err != nil {
		return err
	}
	if definition.Internal {
		return errInternalTask(spec.Task.Name)
	}
	if definition.Elevation {
		return fmt.Errorf("%w: %s cannot be scheduled", domain.ErrInvalidInput, spec.Task.Name)
	}
	if definition.ExecutionPolicy {
		if err := domain.ValidateArgv(spec.Task.Argv()); err != nil {
			return err
		}
	}
	if err := spec.Task.CheckPolicy(s.rules.policy()); err != nil {
		return err
	}
	ids := spec.HostIDs
	if spec.Targets != nil {
		if ids, err = s.targets.ruleHosts(ctx, principal, *spec.Targets, expectTargetsHash); err != nil {
			return err
		}
		if len(ids) > spec.MaxTargets {
			return fmt.Errorf("%w: the rule matches %d hosts, more than maxTargets %d", domain.ErrInvalidInput, len(ids), spec.MaxTargets)
		}
	}
	// Only the schedule's stored confirmation counts, as at a firing.
	targets, err := s.builder.operationTargetsFor(domain.WithConfirmedEnvironments(ctx, spec.ConfirmEnvironment), principal, ids, definition.Connectors...)
	if err != nil {
		return err
	}
	// An Operation built and dropped applies the task bounds.
	_, err = resource.NewOperation(principal.WorkspaceID, actorOf(principal),
		resource.OperationSpec{Targets: targets, Task: spec.Task, Concurrency: spec.Concurrency, Retry: spec.Retry}, s.rules.now())
	return err
}

// prepareSchedule applies the defaults a submission would.
func prepareSchedule(spec *resource.ScheduleSpec) error {
	if spec.Task.Name != "" {
		task, err := spec.Task.Normalized()
		if err != nil {
			return err
		}
		spec.Task = task
	}
	return spec.Normalize()
}

// CreateSchedule stores an enabled schedule. expectTargetsHash, from a
// preview, binds a rule to the Hosts that were reviewed.
func (s *ScheduleService) CreateSchedule(ctx context.Context, principal domain.Principal, name string, spec resource.ScheduleSpec,
	expectTargetsHash string) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	if err := prepareSchedule(&spec); err != nil {
		return nil, err
	}
	now := s.rules.now()
	schedule, err := resource.NewSchedule(principal.WorkspaceID, name, spec, actorOf(principal), now)
	if err != nil {
		return nil, err
	}
	next, err := spec.Timetable.Next(now)
	if err != nil {
		return nil, err
	}
	schedule.Status.NextFireAt = &next
	if err := s.checkSchedule(ctx, principal, schedule.Spec, expectTargetsHash); err != nil {
		return nil, err
	}
	if err := s.schedules.CreateSchedule(ctx, schedule); err != nil {
		return nil, err
	}
	return schedule, nil
}

// scheduleAt reads a schedule that must be at revision expected.
func (s *ScheduleService) scheduleAt(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) (*resource.Schedule, error) {
	schedule, err := s.schedules.GetSchedule(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if schedule.Revision != expected {
		return nil, resource.ErrConflict
	}
	return schedule, nil
}

// requireStoredSchedule is requireStoredWork for a stored schedule: by the
// hosts or rule it acts on today, not by a new definition.
func (s *ScheduleService) requireStoredSchedule(ctx context.Context, principal domain.Principal, schedule *resource.Schedule) error {
	if sameActor(principal, schedule.RunsAs.UserID, schedule.RunsAs.APITokenID) {
		return nil
	}
	var environments []int
	var err error
	if schedule.Spec.Targets != nil {
		environments, err = s.targets.ruleEnvironments(ctx, principal.WorkspaceID, *schedule.Spec.Targets)
	} else {
		environments, err = s.actors.hostEnvironments(ctx, principal.WorkspaceID, schedule.Spec.HostIDs)
	}
	if err != nil {
		return err
	}
	return s.actors.requireStoredWork(ctx, principal, environments, domain.PermissionRunsExecute)
}

// UpdateSchedule replaces the definition and makes the caller the principal.
// A disabled or suspended schedule stays so.
func (s *ScheduleService) UpdateSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
	spec resource.ScheduleSpec, expectTargetsHash string) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	if err := prepareSchedule(&spec); err != nil {
		return nil, err
	}
	schedule, err := s.scheduleAt(ctx, principal, id, expected)
	if err != nil {
		return nil, err
	}
	if err := s.requireStoredSchedule(ctx, principal, schedule); err != nil {
		return nil, err
	}
	now := s.rules.now()
	next, err := spec.Timetable.Next(now)
	if err != nil {
		return nil, err
	}
	if err := s.checkSchedule(ctx, principal, spec, expectTargetsHash); err != nil {
		return nil, err
	}
	// An unchanged timetable keeps a firing that is already due.
	change := resource.ScheduleRedefined
	if schedule.Spec.Timetable.Cron != spec.Timetable.Cron || schedule.Spec.Timetable.TimeZone != spec.Timetable.TimeZone {
		change = resource.ScheduleChanged
		if schedule.Enabled {
			schedule.Status.NextFireAt = &next
		}
	}
	schedule.Spec, schedule.RunsAs, schedule.Revision, schedule.UpdatedAt = spec, actorOf(principal), expected+1, now
	if err := s.schedules.UpdateSchedule(ctx, schedule, expected, change); err != nil {
		return nil, err
	}
	return schedule, nil
}

// EnableSchedule makes the caller the principal, so it checks the definition
// as a create does; confirmEnvironment replaces the stored confirmation. The
// next firing is the first after now.
func (s *ScheduleService) EnableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
	confirmEnvironment []string) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	schedule, err := s.scheduleAt(ctx, principal, id, expected)
	if err != nil {
		return nil, err
	}
	if err := s.requireStoredSchedule(ctx, principal, schedule); err != nil {
		return nil, err
	}
	spec := schedule.Spec
	spec.ConfirmEnvironment = slices.Clone(confirmEnvironment)
	if err := spec.Normalize(); err != nil {
		return nil, err
	}
	now := s.rules.now()
	next, err := spec.Timetable.Next(now)
	if err != nil {
		return nil, err
	}
	if err := s.checkSchedule(ctx, principal, spec, ""); err != nil {
		return nil, err
	}
	schedule.Spec, schedule.Enabled, schedule.RunsAs = spec, true, actorOf(principal)
	schedule.Status.NextFireAt, schedule.Status.SuspendedReason = &next, ""
	schedule.Revision, schedule.UpdatedAt = expected+1, now
	if err := s.schedules.UpdateSchedule(ctx, schedule, expected, resource.ScheduleEnabled); err != nil {
		return nil, err
	}
	return schedule, nil
}

// DisableSchedule stops a schedule. It checks permission only (by what the
// schedule acts on today), so it
// works on a schedule that could no longer be created, and keeps the
// principal.
func (s *ScheduleService) DisableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	schedule, err := s.scheduleAt(ctx, principal, id, expected)
	if err != nil {
		return nil, err
	}
	if err := s.requireStoredSchedule(ctx, principal, schedule); err != nil {
		return nil, err
	}
	schedule.Enabled, schedule.Status.NextFireAt = false, nil
	schedule.Revision, schedule.UpdatedAt = expected+1, s.rules.now()
	if err := s.schedules.UpdateSchedule(ctx, schedule, expected, resource.ScheduleDisabled); err != nil {
		return nil, err
	}
	return schedule, nil
}

func (s *ScheduleService) DeleteSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error {
	if err := s.scheduleWriter(principal); err != nil {
		return err
	}
	schedule, err := s.schedules.GetSchedule(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return err
	}
	if err := s.requireStoredSchedule(ctx, principal, schedule); err != nil {
		return err
	}
	return s.schedules.DeleteSchedule(ctx, principal.WorkspaceID, id, expected)
}

// GetSchedule finds a schedule by ID or name.
func (s *ScheduleService) GetSchedule(ctx context.Context, principal domain.Principal, ref string) (*resource.Schedule, error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.schedules == nil {
		return nil, errNoSchedules
	}
	schedule, err := s.schedules.GetSchedule(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	redactSchedule(principal, schedule)
	return schedule, nil
}

func (s *ScheduleService) ListSchedules(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Schedule], error) {
	if err := authorizeRead(principal, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.schedules == nil {
		return nil, errNoSchedules
	}
	limit = resource.PageLimit(limit)
	schedules, err := s.schedules.ListSchedules(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	for i := range schedules {
		redactSchedule(principal, &schedules[i])
	}
	page := &resource.Page[resource.Schedule]{Items: schedules}
	if len(schedules) == limit {
		page.NextCursor = string(schedules[len(schedules)-1].ID)
	}
	return page, nil
}

// redactSchedule hides the task input from callers that cannot execute runs,
// as for Operations (AUDIT S-04).
func redactSchedule(principal domain.Principal, schedule *resource.Schedule) {
	if principal.Role.Allows(domain.PermissionRunsExecute) {
		return
	}
	schedule.Spec.Task = schedule.Spec.Task.Redacted()
}
