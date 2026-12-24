package managedresource

import (
	"context"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// scheduleDefinition is a schedule as a caller writes it. Its
// confirmEnvironment is stored as the standing confirmation.
type scheduleDefinition struct {
	Description string                     `json:"description,omitempty"`
	Timetable   resource.ScheduleTimetable `json:"timetable"`
	Task        resource.TaskSpec          `json:"task"`
	Concurrency int                        `json:"concurrency,omitempty"`
	Retry       *resource.RetrySpec        `json:"retry,omitempty"`
	HostIDs     []resource.ID              `json:"hostIds,omitempty"`
	Targets     *domain.TargetRule         `json:"targets,omitempty"`
	MaxTargets  int                        `json:"maxTargets,omitempty"`
	// ExpectTargetsHash, from a preview, binds a rule to the reviewed Hosts.
	ExpectTargetsHash  string                    `json:"expectTargetsHash,omitempty"`
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

func (d scheduleDefinition) spec() resource.ScheduleSpec {
	return resource.ScheduleSpec{Description: d.Description, Timetable: d.Timetable, Task: d.Task, Concurrency: d.Concurrency, Retry: d.Retry,
		HostIDs: d.HostIDs, Targets: d.Targets, MaxTargets: d.MaxTargets, ConfirmEnvironment: d.ConfirmEnvironment}
}

type scheduleRequest struct {
	Name string `json:"name"`
	scheduleDefinition
}

// scheduleUpdateRequest replaces the whole definition; the name is immutable.
type scheduleUpdateRequest struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
	scheduleDefinition
}

type scheduleEnableRequest struct {
	ExpectedRevision   uint64                    `json:"expectedRevision"`
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

type scheduleDisableRequest struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
}

// @Summary List schedules
// @Description The task input is hidden without runs:execute.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.Schedule]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules [get]
func (h *Handler) ListSchedules(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.Schedule], error) {
		return h.schedules.ListSchedules(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a schedule
// @Description A timetable for a task (ADR-073, ADR-081), stored enabled; it runs as the caller. A rule needs maxTargets, and confirmEnvironment must name every protected environment the targets are in.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body scheduleRequest true "Request"
// @Success 201 {object} resource.Schedule
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules [post]
func (h *Handler) CreateSchedule(c echo.Context) error {
	var request scheduleRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.Schedule, error) {
		return h.schedules.CreateSchedule(ctx, p, request.Name, request.spec(), request.ExpectTargetsHash)
	})
}

// @Summary Get a schedule
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Schedule ID or name"
// @Success 200 {object} resource.Schedule
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules/{id} [get]
func (h *Handler) GetSchedule(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.Schedule, error) {
		return h.schedules.GetSchedule(ctx, p, c.Param("id"))
	})
}

// @Summary Replace a schedule definition
// @Description The name is immutable and the caller becomes the principal. A disabled schedule stays disabled. A stale expectedRevision is refused with 409.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Schedule ID"
// @Param request body scheduleUpdateRequest true "Request"
// @Success 200 {object} resource.Schedule
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules/{id} [put]
func (h *Handler) UpdateSchedule(c echo.Context) error {
	var id resource.ID
	var request scheduleUpdateRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Schedule, error) {
		return h.schedules.UpdateSchedule(ctx, p, id, request.ExpectedRevision, request.spec(), request.ExpectTargetsHash)
	})
}

// @Summary Enable a schedule
// @Description The caller becomes the principal, the definition is checked again and confirmEnvironment replaces the standing confirmation. The next firing is the first after now.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Schedule ID"
// @Param request body scheduleEnableRequest true "Request"
// @Success 200 {object} resource.Schedule
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules/{id}/enable [post]
func (h *Handler) EnableSchedule(c echo.Context) error {
	var id resource.ID
	var request scheduleEnableRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Schedule, error) {
		return h.schedules.EnableSchedule(ctx, p, id, request.ExpectedRevision, request.ConfirmEnvironment)
	})
}

// @Summary Disable a schedule
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Schedule ID"
// @Param request body scheduleDisableRequest true "Request"
// @Success 200 {object} resource.Schedule
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules/{id}/disable [post]
func (h *Handler) DisableSchedule(c echo.Context) error {
	var id resource.ID
	var request scheduleDisableRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Schedule, error) {
		return h.schedules.DisableSchedule(ctx, p, id, request.ExpectedRevision)
	})
}

// @Summary Delete a schedule
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Schedule ID"
// @Param revision query int true "Expected revision"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/schedules/{id} [delete]
func (h *Handler) DeleteSchedule(c echo.Context) error {
	var id resource.ID
	var revision uint64
	return call(c, http.StatusNoContent, all(pathID(c, &id), func() (err error) {
		revision, err = strconv.ParseUint(c.QueryParam("revision"), 10, 64)
		return err
	}), func(ctx context.Context, p domain.Principal) (struct{}, error) {
		return struct{}{}, h.schedules.DeleteSchedule(ctx, p, id, revision)
	})
}
