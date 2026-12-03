package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Schedules (ADR-073 §5): reading needs operations:read, every write
// runs:execute. A schedule runs as whoever last created, changed or enabled
// it. Firing is in managed_schedule_fire.go.

var errNoSchedules = fmt.Errorf("%w: this server stores no schedules", domain.ErrInvalidInput)

// scheduleWriter authorizes a write before anything else, so a caller without
// permission learns nothing about schedules.
func (s *ManagedResourceService) scheduleWriter(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionRunsExecute) {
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
func (s *ManagedResourceService) checkSchedule(ctx context.Context, principal domain.Principal, spec resource.ScheduleSpec, expectTargetsHash string) error {
	if spec.Targets == nil && expectTargetsHash != "" {
		return fmt.Errorf("%w: expectTargetsHash requires targets", domain.ErrInvalidInput)
	}
	connectors := []resource.ConnectorKind{resource.ConnectorSSH}
	if spec.Run != nil {
		if err := domain.ValidateArgv(spec.Run.Argv); err != nil {
			return err
		}
		if err := s.policy().Check(spec.Run.Argv); err != nil {
			return err
		}
	} else {
		connectors = capabilityConnectors(spec.Capability.Name)
	}
	ids := spec.HostIDs
	if spec.Targets != nil {
		var err error
		if ids, err = s.ruleHosts(ctx, principal, *spec.Targets, expectTargetsHash); err != nil {
			return err
		}
		if len(ids) > spec.MaxTargets {
			return fmt.Errorf("%w: the rule matches %d hosts, more than maxTargets %d", domain.ErrInvalidInput, len(ids), spec.MaxTargets)
		}
	}
	// Only the schedule's stored confirmation counts, as at a firing.
	targets, err := s.operationTargets(domain.WithConfirmedEnvironments(ctx, spec.ConfirmEnvironment), principal.WorkspaceID, ids, connectors...)
	if err != nil {
		return err
	}
	// An Operation built and dropped applies the run and capability bounds.
	operation := resource.OperationSpec{Targets: targets, Run: spec.Run, Capability: spec.Capability}
	if spec.Run != nil {
		_, err = resource.NewRunOperation(principal.WorkspaceID, actorOf(principal), operation, time.Now().UTC())
		return err
	}
	capability := *spec.Capability
	operation.Capability = &capability
	_, err = resource.NewCapabilityOperation(principal.WorkspaceID, actorOf(principal), operation, time.Now().UTC())
	return err
}

// prepareSchedule applies the defaults a submission would.
func prepareSchedule(spec *resource.ScheduleSpec) error {
	if spec.Capability != nil && spec.Capability.TimeoutSeconds == 0 {
		capability := *spec.Capability
		capability.TimeoutSeconds = resource.DefaultCapabilityTimeoutSecs
		spec.Capability = &capability
	}
	return spec.Normalize()
}

// CreateSchedule stores an enabled schedule. expectTargetsHash, from a
// preview, binds a rule to the Hosts that were reviewed.
func (s *ManagedResourceService) CreateSchedule(ctx context.Context, principal domain.Principal, name string, spec resource.ScheduleSpec,
	expectTargetsHash string) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	if err := prepareSchedule(&spec); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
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
func (s *ManagedResourceService) scheduleAt(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) (*resource.Schedule, error) {
	schedule, err := s.schedules.GetSchedule(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if schedule.Revision != expected {
		return nil, resource.ErrConflict
	}
	return schedule, nil
}

// UpdateSchedule replaces the definition and makes the caller the principal.
// A disabled or suspended schedule stays so.
func (s *ManagedResourceService) UpdateSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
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
	now := time.Now().UTC()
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
func (s *ManagedResourceService) EnableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
	confirmEnvironment []string) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	schedule, err := s.scheduleAt(ctx, principal, id, expected)
	if err != nil {
		return nil, err
	}
	spec := schedule.Spec
	spec.ConfirmEnvironment = slices.Clone(confirmEnvironment)
	if err := spec.Normalize(); err != nil {
		return nil, err
	}
	now := time.Now().UTC()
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

// DisableSchedule stops a schedule. It checks nothing but permission, so it
// works on a schedule that could no longer be created, and keeps the
// principal.
func (s *ManagedResourceService) DisableSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) (*resource.Schedule, error) {
	if err := s.scheduleWriter(principal); err != nil {
		return nil, err
	}
	schedule, err := s.scheduleAt(ctx, principal, id, expected)
	if err != nil {
		return nil, err
	}
	schedule.Enabled, schedule.Status.NextFireAt = false, nil
	schedule.Revision, schedule.UpdatedAt = expected+1, time.Now().UTC()
	if err := s.schedules.UpdateSchedule(ctx, schedule, expected, resource.ScheduleDisabled); err != nil {
		return nil, err
	}
	return schedule, nil
}

func (s *ManagedResourceService) DeleteSchedule(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error {
	if err := s.scheduleWriter(principal); err != nil {
		return err
	}
	return s.schedules.DeleteSchedule(ctx, principal.WorkspaceID, id, expected)
}

// GetSchedule finds a schedule by ID or name.
func (s *ManagedResourceService) GetSchedule(ctx context.Context, principal domain.Principal, ref string) (*resource.Schedule, error) {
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

func (s *ManagedResourceService) ListSchedules(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Schedule], error) {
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

// redactSchedule hides arguments and capability input from callers that cannot
// execute runs, as for Operations (AUDIT S-04).
func redactSchedule(principal domain.Principal, schedule *resource.Schedule) {
	if principal.Role.Allows(domain.PermissionRunsExecute) {
		return
	}
	if schedule.Spec.Run != nil {
		run := *schedule.Spec.Run
		run.Argv = nil
		schedule.Spec.Run = &run
	}
	if schedule.Spec.Capability != nil {
		capability := *schedule.Spec.Capability
		capability.Input = nil
		schedule.Spec.Capability = &capability
	}
}
