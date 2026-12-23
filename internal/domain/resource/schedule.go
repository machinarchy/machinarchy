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

// ScheduleSpec is the definition a caller writes. task says what runs, and one
// of hostIds and targets where. It is stored sealed: the task input may hold a
// secret.
type ScheduleSpec struct {
	Description string             `json:"description,omitempty"`
	Timetable   ScheduleTimetable  `json:"timetable"`
	Task        TaskSpec           `json:"task"`
	Concurrency int                `json:"concurrency,omitempty"`
	Retry       *RetrySpec         `json:"retry,omitempty"`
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
	// LastFiring is the last time the schedule was due and what came of it.
	LastFiring *ScheduleFiring `json:"lastFiring,omitempty"`
	// LastRun is the latest run of the schedule that has ended. It is read from
	// the runs, not stored; a cancelled run does not count.
	LastRun *ScheduleRun `json:"lastRun,omitempty"`
}

// ScheduleRun says how a run of a schedule ended.
type ScheduleRun struct {
	OperationID ID             `json:"operationId"`
	State       OperationState `json:"state"`
}

// Schedule creates Operations on a timetable (ADR-073).
type Schedule struct {
	ID          ID                 `json:"id"`
	WorkspaceID domain.WorkspaceID `json:"workspaceId"`
	Name        string             `json:"name"`
	Spec        ScheduleSpec       `json:"spec"`
	Enabled     bool               `json:"enabled"`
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
	// ScheduleRedefined is a change that leaves the timetable alone: the store
	// keeps the next firing it holds, which may have moved since the read.
	ScheduleRedefined ScheduleChange = "redefined"
)

// ScheduleRepository stores Schedules. Every write records its audit event in
// the same transaction.
type ScheduleRepository interface {
	// CreateSchedule refuses a taken name and more than MaxSchedules.
	CreateSchedule(ctx context.Context, schedule *Schedule) error
	// GetSchedule finds a schedule by ID or name.
	GetSchedule(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*Schedule, error)
	// ListSchedules returns schedules ordered by ID, after the given ID.
	ListSchedules(ctx context.Context, workspaceID domain.WorkspaceID, after ID, limit int) ([]Schedule, error)
	// UpdateSchedule stores schedule, which carries the next revision, over
	// the one at revision expected.
	UpdateSchedule(ctx context.Context, schedule *Schedule, expected uint64, change ScheduleChange) error
	DeleteSchedule(ctx context.Context, workspaceID domain.WorkspaceID, id ID, expected uint64) error
}

// NewSchedule builds an enabled schedule that has no next firing yet.
func NewSchedule(workspaceID domain.WorkspaceID, name string, spec ScheduleSpec, actor ActorRef, now time.Time) (*Schedule, error) {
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
// The task itself is checked as an Operation is.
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
	case s.Task.Name == "":
		return fmt.Errorf("%w: give a task", domain.ErrInvalidInput)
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

// What came of a scheduled time (ADR-073 §3–§8).
type FiringOutcome string

const (
	FiringFired     FiringOutcome = "fired"
	FiringSkipped   FiringOutcome = "skipped"
	FiringRefused   FiringOutcome = "refused"
	FiringMissed    FiringOutcome = "missed"
	FiringSuspended FiringOutcome = "suspended"
)

// ScheduleFiring records one handling of a due schedule. Reason is a code,
// empty when an Operation was created. For a missed firing, ScheduledFor is
// the first time that was missed.
type ScheduleFiring struct {
	ScheduledFor time.Time     `json:"scheduledFor"`
	Outcome      FiringOutcome `json:"outcome" enums:"fired,skipped,refused,missed,suspended"`
	Reason       string        `json:"reason,omitempty"`
	OperationID  ID            `json:"operationId,omitempty"`
}

// maxMissedCounted bounds the count of missed times after a long outage.
const maxMissedCounted = 1000

// DueTimes says what is owed at now for a schedule whose next firing was
// first, a time not after now.
type DueTimes struct {
	// Fire is the latest due time inside the starting deadline; zero when
	// there is none. It is the only one that may still run.
	Fire time.Time
	// Missed counts the due times that will never run, from first on;
	// MissedMore says the count stopped at its bound.
	Missed     int
	MissedMore bool
	// Next is the first time after now.
	Next time.Time
}

// Due works out DueTimes (ADR-073 §3).
func (t ScheduleTimetable) Due(first, now time.Time) (DueTimes, error) {
	var due DueTimes
	parsed, err := ParseTimetable(t.Cron, t.TimeZone)
	if err != nil {
		return due, err
	}
	next, ok := parsed.Next(now)
	if !ok {
		return due, fmt.Errorf("%w: the timetable never occurs", domain.ErrInvalidInput)
	}
	due.Next = next
	from := first
	if earliest := now.Add(-time.Duration(t.StartingDeadlineSeconds) * time.Second); earliest.After(from) {
		from = earliest
	}
	for at, ok := parsed.Next(from.Add(-time.Nanosecond)); ok && !at.After(now); at, ok = parsed.Next(at) {
		due.Fire = at
	}
	for at, ok := first, true; ok && !at.After(now) && !at.Equal(due.Fire); at, ok = parsed.Next(at) {
		if due.Missed == maxMissedCounted {
			due.MissedMore = true
			break
		}
		due.Missed++
	}
	return due, nil
}

// ScheduleKey names a schedule.
type ScheduleKey struct {
	WorkspaceID domain.WorkspaceID
	ID          ID
}

// FiringCommit is everything one handling of a due schedule writes.
type FiringCommit struct {
	// Next is the new next firing; nil suspends the schedule with
	// Firing.Reason.
	Next       *time.Time
	Firing     ScheduleFiring
	Missed     int
	MissedMore bool
	// Operation is created when the outcome is fired, with OperationActor on
	// its audit event.
	Operation      *Operation
	OperationActor domain.AuditActor
	At             time.Time
}

// ScheduleFiringRepository is what firing needs from storage.
type ScheduleFiringRepository interface {
	// ListScheduleKeys returns the enabled schedules of every workspace in
	// (workspace, ID) order, after the given key.
	ListScheduleKeys(ctx context.Context, after ScheduleKey, limit int) ([]ScheduleKey, error)
	// ScheduleHasUnfinishedOperation reports whether an Operation of the
	// schedule has not finished.
	ScheduleHasUnfinishedOperation(ctx context.Context, workspaceID domain.WorkspaceID, id ID) (bool, error)
	// CommitFiring writes commit in one transaction, if schedule still has the
	// revision and next firing it was read with; else it returns ErrConflict
	// and writes nothing.
	CommitFiring(ctx context.Context, schedule *Schedule, commit FiringCommit) error
}
