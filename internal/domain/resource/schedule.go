package resource

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Schedule bounds (ADR-073).
const (
	MaxSchedules           = 100
	maxScheduleDescription = 512
	maxConfirmedNames      = 20
)

var ErrScheduleNotFound = errors.New("schedule not found")

// ScheduleTimetable says when a schedule fires (ADR-073 §2, §3).
type ScheduleTimetable struct {
	Cron string `json:"cron"`
	// TimeZone is an IANA name; empty means UTC.
	TimeZone string `json:"timeZone,omitempty"`
	// StartingDeadlineSeconds is how late a firing may still start: 60 to
	// 86400, 300 when omitted.
	StartingDeadlineSeconds int `json:"startingDeadlineSeconds,omitempty"`
}

// ScheduleSpec is the definition a caller writes. Exactly one of run and
// capability says what runs, and one of hostIds and targets where. It is
// stored sealed: arguments may hold a secret.
type ScheduleSpec struct {
	Description string             `json:"description,omitempty"`
	Timetable   ScheduleTimetable  `json:"timetable"`
	Run         *RunSpec           `json:"run,omitempty"`
	Capability  *CapabilitySpec    `json:"capability,omitempty"`
	HostIDs     []ID               `json:"hostIds,omitempty"`
	Targets     *domain.TargetRule `json:"targets,omitempty"`
	// MaxTargets bounds a rule: a firing that matches more Hosts is refused.
	MaxTargets int `json:"maxTargets,omitempty"`
	// ConfirmEnvironment is the standing confirmation of protected
	// environments (ADR-073 §6).
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// ScheduleStatus is written by the server.
type ScheduleStatus struct {
	// NextFireAt is absent while the schedule is disabled.
	NextFireAt      *time.Time `json:"nextFireAt,omitempty"`
	SuspendedReason string     `json:"suspendedReason,omitempty"`
}

// Schedule creates Operations on a timetable (ADR-073).
type Schedule struct {
	ID          ID           `json:"id"`
	WorkspaceID int          `json:"workspaceId"`
	Name        string       `json:"name"`
	Spec        ScheduleSpec `json:"spec"`
	Enabled     bool         `json:"enabled"`
	// RunsAs is who last created, changed or enabled the schedule.
	RunsAs    ActorRef       `json:"runsAs"`
	Status    ScheduleStatus `json:"status"`
	Revision  uint64         `json:"revision"`
	CreatedAt time.Time      `json:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt"`
	CreatedBy int            `json:"createdBy"`
}

// ScheduleChange is what a write did, for its audit event.
type ScheduleChange string

const (
	ScheduleChanged  ScheduleChange = "updated"
	ScheduleEnabled  ScheduleChange = "enabled"
	ScheduleDisabled ScheduleChange = "disabled"
)

// ScheduleRepository stores Schedules. Every write records its audit event in
// the same transaction.
type ScheduleRepository interface {
	// CreateSchedule refuses a taken name and more than MaxSchedules.
	CreateSchedule(ctx context.Context, schedule *Schedule) error
	// GetSchedule finds a schedule by ID or name.
	GetSchedule(ctx context.Context, workspaceID int, ref string) (*Schedule, error)
	// ListSchedules returns schedules ordered by ID, after the given ID.
	ListSchedules(ctx context.Context, workspaceID int, after ID, limit int) ([]Schedule, error)
	// UpdateSchedule stores schedule, which carries the next revision, over
	// the one at revision expected.
	UpdateSchedule(ctx context.Context, schedule *Schedule, expected uint64, change ScheduleChange) error
	DeleteSchedule(ctx context.Context, workspaceID int, id ID, expected uint64) error
}

// NewSchedule builds an enabled schedule that has no next firing yet.
func NewSchedule(workspaceID int, name string, spec ScheduleSpec, actor ActorRef, now time.Time) (*Schedule, error) {
	id, err := NewResourceID()
	if err != nil {
		return nil, err
	}
	// The group name syntax (ADR-073 §1).
	if len(name) > maxGroupName || !groupNamePattern.MatchString(name) {
		return nil, fmt.Errorf("%w: a schedule name is 1 to %d characters of a-z, 0-9, '_', '.' and '-', starting and ending with a letter or digit", domain.ErrInvalidInput, maxGroupName)
	}
	if _, err := ParseResourceID(name); err == nil {
		return nil, fmt.Errorf("%w: a schedule name cannot have the form of a resource ID", domain.ErrInvalidInput)
	}
	s := &Schedule{ID: id, WorkspaceID: workspaceID, Name: name, Spec: spec, Enabled: true, RunsAs: actor,
		Revision: 1, CreatedAt: now.UTC(), UpdatedAt: now.UTC(), CreatedBy: actor.UserID}
	if err := s.Spec.Normalize(); err != nil {
		return nil, err
	}
	return s, nil
}

// Normalize fills defaults and checks everything that needs no stored state.
// The run or capability itself is checked as an Operation is.
func (s *ScheduleSpec) Normalize() error {
	s.Description = strings.TrimSpace(s.Description)
	if len(s.Description) > maxScheduleDescription {
		return fmt.Errorf("%w: a schedule description is at most %d characters", domain.ErrInvalidInput, maxScheduleDescription)
	}
	if s.Timetable.TimeZone == "" {
		s.Timetable.TimeZone = "UTC"
	}
	if s.Timetable.StartingDeadlineSeconds == 0 {
		s.Timetable.StartingDeadlineSeconds = DefaultStartingDeadlineSeconds
	}
	if d := s.Timetable.StartingDeadlineSeconds; d < MinStartingDeadlineSeconds || d > MaxStartingDeadlineSeconds {
		return fmt.Errorf("%w: startingDeadlineSeconds must be %d to %d", domain.ErrInvalidInput, MinStartingDeadlineSeconds, MaxStartingDeadlineSeconds)
	}
	if _, err := ParseTimetable(s.Timetable.Cron, s.Timetable.TimeZone); err != nil {
		return err
	}
	switch {
	case (s.Run == nil) == (s.Capability == nil):
		return fmt.Errorf("%w: give either run or capability", domain.ErrInvalidInput)
	case (len(s.HostIDs) == 0) == (s.Targets == nil):
		return fmt.Errorf("%w: give either hostIds or targets", domain.ErrInvalidInput)
	case s.Targets == nil && s.MaxTargets != 0:
		return fmt.Errorf("%w: maxTargets applies to targets only", domain.ErrInvalidInput)
	case s.Targets != nil && (s.MaxTargets < 1 || s.MaxTargets > MaxOperationTargets):
		return fmt.Errorf("%w: targets need maxTargets from 1 to %d", domain.ErrInvalidInput, MaxOperationTargets)
	case len(s.HostIDs) > MaxOperationTargets:
		return fmt.Errorf("%w: a schedule names at most %d hosts", domain.ErrInvalidInput, MaxOperationTargets)
	case len(s.ConfirmEnvironment) > maxConfirmedNames:
		return fmt.Errorf("%w: confirmEnvironment holds at most %d names", domain.ErrInvalidInput, maxConfirmedNames)
	}
	if s.Targets != nil {
		return s.Targets.Validate()
	}
	if sorted := slices.Sorted(slices.Values(s.HostIDs)); len(slices.Compact(sorted)) != len(s.HostIDs) {
		return fmt.Errorf("%w: hostIds repeats a host", domain.ErrInvalidInput)
	}
	return nil
}

// Next returns the first firing after the given time. A timetable that never
// occurs is invalid.
func (t ScheduleTimetable) Next(after time.Time) (time.Time, error) {
	parsed, err := ParseTimetable(t.Cron, t.TimeZone)
	if err != nil {
		return time.Time{}, err
	}
	next, ok := parsed.Next(after)
	if !ok {
		return time.Time{}, fmt.Errorf("%w: the timetable never occurs", domain.ErrInvalidInput)
	}
	return next, nil
}
