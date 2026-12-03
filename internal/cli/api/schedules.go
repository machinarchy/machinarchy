package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ScheduleClient is the scheduled runs surface of the managed API (ADR-073). A
// server that predates schedules answers these calls with 404.
type ScheduleClient interface {
	ListSchedules(ctx context.Context, cursor string) (Page[Schedule], error)
	// GetSchedule finds a schedule by ID or name.
	GetSchedule(ctx context.Context, ref string) (*Schedule, error)
	// CreateSchedule and UpdateSchedule bind a rule to the previewed hosts
	// when expectTargetsHash is not empty.
	CreateSchedule(ctx context.Context, name string, spec ScheduleSpec, expectTargetsHash string) (*Schedule, error)
	UpdateSchedule(ctx context.Context, id string, revision uint64, spec ScheduleSpec, expectTargetsHash string) (*Schedule, error)
	EnableSchedule(ctx context.Context, id string, revision uint64) (*Schedule, error)
	DisableSchedule(ctx context.Context, id string, revision uint64) (*Schedule, error)
	DeleteSchedule(ctx context.Context, id string, revision uint64) error
}

var _ ScheduleClient = (*HTTPClient)(nil)

// ScheduleTimetable says when a schedule fires.
type ScheduleTimetable struct {
	Cron                    string `json:"cron" yaml:"cron"`
	TimeZone                string `json:"timeZone,omitempty" yaml:"timeZone,omitempty"`
	StartingDeadlineSeconds int    `json:"startingDeadlineSeconds,omitempty" yaml:"startingDeadlineSeconds,omitempty"`
}

// ScheduleSpec is the definition a caller writes: run or capability, and
// hostIds or targets.
type ScheduleSpec struct {
	Description string            `json:"description,omitempty" yaml:"description,omitempty"`
	Timetable   ScheduleTimetable `json:"timetable" yaml:"timetable"`
	Run         *RunSpec          `json:"run,omitempty" yaml:"run,omitempty"`
	Capability  *CapabilitySpec   `json:"capability,omitempty" yaml:"capability,omitempty"`
	HostIDs     []string          `json:"hostIds,omitempty" yaml:"hostIds,omitempty"`
	Targets     *TargetRule       `json:"targets,omitempty" yaml:"targets,omitempty"`
	MaxTargets  int               `json:"maxTargets,omitempty" yaml:"maxTargets,omitempty"`
	// ConfirmEnvironment is the standing confirmation of protected
	// environments; the client sends what the user confirmed.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty" yaml:"confirmEnvironment,omitempty"`
}

// ScheduleFiring is the last time a schedule was due and what came of it.
type ScheduleFiring struct {
	ScheduledFor time.Time `json:"scheduledFor" yaml:"scheduledFor"`
	Outcome      string    `json:"outcome" yaml:"outcome"`
	Reason       string    `json:"reason,omitempty" yaml:"reason,omitempty"`
	OperationID  string    `json:"operationId,omitempty" yaml:"operationId,omitempty"`
}

type ScheduleStatus struct {
	NextFireAt      *time.Time      `json:"nextFireAt,omitempty" yaml:"nextFireAt,omitempty"`
	SuspendedReason string          `json:"suspendedReason,omitempty" yaml:"suspendedReason,omitempty"`
	LastFiring      *ScheduleFiring `json:"lastFiring,omitempty" yaml:"lastFiring,omitempty"`
}

// ScheduleActor is who a schedule runs as.
type ScheduleActor struct {
	UserID     int `json:"userId,omitempty" yaml:"userId,omitempty"`
	APITokenID int `json:"apiTokenId,omitempty" yaml:"apiTokenId,omitempty"`
}

type Schedule struct {
	ID        string         `json:"id" yaml:"id"`
	Name      string         `json:"name" yaml:"name"`
	Spec      ScheduleSpec   `json:"spec" yaml:"spec"`
	Enabled   bool           `json:"enabled" yaml:"enabled"`
	RunsAs    ScheduleActor  `json:"runsAs" yaml:"runsAs"`
	Status    ScheduleStatus `json:"status" yaml:"status"`
	Revision  uint64         `json:"revision" yaml:"revision"`
	CreatedAt time.Time      `json:"createdAt" yaml:"createdAt"`
	UpdatedAt time.Time      `json:"updatedAt" yaml:"updatedAt"`
}

// scheduleBody is a definition as it is written.
type scheduleBody struct {
	Name             string `json:"name,omitempty"`
	ExpectedRevision uint64 `json:"expectedRevision,omitempty"`
	ScheduleSpec
	ExpectTargetsHash string `json:"expectTargetsHash,omitempty"`
}

func (c *HTTPClient) ListSchedules(ctx context.Context, cursor string) (Page[Schedule], error) {
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	var page Page[Schedule]
	err := c.get(ctx, withQuery(managedPath("schedules"), values), &page)
	return page, err
}

func (c *HTTPClient) GetSchedule(ctx context.Context, ref string) (*Schedule, error) {
	var schedule Schedule
	if err := c.get(ctx, managedPath("schedules", ref), &schedule); err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (c *HTTPClient) CreateSchedule(ctx context.Context, name string, spec ScheduleSpec, expectTargetsHash string) (*Schedule, error) {
	spec.ConfirmEnvironment = c.confirmedEnvs()
	return c.writeSchedule(ctx, http.MethodPost, managedPath("schedules"),
		scheduleBody{Name: name, ScheduleSpec: spec, ExpectTargetsHash: expectTargetsHash})
}

// UpdateSchedule replaces the whole definition at the given revision.
func (c *HTTPClient) UpdateSchedule(ctx context.Context, id string, revision uint64, spec ScheduleSpec, expectTargetsHash string) (*Schedule, error) {
	spec.ConfirmEnvironment = c.confirmedEnvs()
	return c.writeSchedule(ctx, http.MethodPut, managedPath("schedules", id),
		scheduleBody{ExpectedRevision: revision, ScheduleSpec: spec, ExpectTargetsHash: expectTargetsHash})
}

func (c *HTTPClient) EnableSchedule(ctx context.Context, id string, revision uint64) (*Schedule, error) {
	body := struct {
		ExpectedRevision   uint64   `json:"expectedRevision"`
		ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	}{revision, c.confirmedEnvs()}
	return c.writeSchedule(ctx, http.MethodPost, managedPath("schedules", id, "enable"), body)
}

func (c *HTTPClient) DisableSchedule(ctx context.Context, id string, revision uint64) (*Schedule, error) {
	body := struct {
		ExpectedRevision uint64 `json:"expectedRevision"`
	}{revision}
	return c.writeSchedule(ctx, http.MethodPost, managedPath("schedules", id, "disable"), body)
}

func (c *HTTPClient) writeSchedule(ctx context.Context, method, path string, body any) (*Schedule, error) {
	var schedule Schedule
	if err := c.request(ctx, method, path, body, &schedule); err != nil {
		return nil, err
	}
	return &schedule, nil
}

func (c *HTTPClient) DeleteSchedule(ctx context.Context, id string, revision uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(revision, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("schedules", id), values), nil, nil)
}
