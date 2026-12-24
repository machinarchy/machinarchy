package managedresource

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// configPauseRequest is a maintenance window or a suppression.
type configPauseRequest struct {
	// Kind is "window" (startsAt and endsAt) or "suppression" (starts now; endsAt).
	Kind     string    `json:"kind"`
	StartsAt time.Time `json:"startsAt"`
	EndsAt   time.Time `json:"endsAt"`
	// HostID limits a suppression to one Host.
	HostID resource.ID `json:"hostId"`
	Reason string      `json:"reason"`
}

// @Summary Pause enforcement of a config assignment
// @Description Sets a maintenance window (kind window: startsAt and endsAt, at most 7 days long, starting within a year) or a suppression (kind suppression: starts now, endsAt at most 30 days away, optionally for one hostId). While one holds, the Control Manager still checks drift and reports it but applies nothing and counts no attempt. A reason of 1 to 200 characters is required and is audited. An assignment holds at most 20 pauses that have not ended. Needs inventory:write and runs:execute.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Param request body configPauseRequest true "Request"
// @Success 201 {object} resource.ConfigEnforcementPause
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/pauses [post]
func (h *Handler) PauseConfigEnforcement(c echo.Context) error {
	var request configPauseRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.ConfigEnforcementPause, error) {
		return h.enforcement.PauseConfigEnforcement(ctx, p, c.Param("id"), request.Kind, request.HostID, request.StartsAt, request.EndsAt, request.Reason)
	})
}

// @Summary List the pauses of a config assignment
// @Description The maintenance windows and suppressions that have not ended, soonest ending first. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 200 {array} resource.ConfigEnforcementPause
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/pauses [get]
func (h *Handler) ListConfigEnforcementPauses(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) ([]resource.ConfigEnforcementPause, error) {
		return h.enforcement.ListConfigEnforcementPauses(ctx, p, c.Param("id"))
	})
}

// @Summary End a pause of a config assignment early
// @Description Removes a maintenance window or suppression; audited. Needs inventory:write and runs:execute.
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Param pauseId path string true "Pause ID"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/pauses/{pauseId} [delete]
func (h *Handler) ResumeConfigEnforcement(c echo.Context) error {
	// The ID is checked by the service after the caller is authorized.
	return call(c, http.StatusNoContent, nil, func(ctx context.Context, p domain.Principal) (struct{}, error) {
		return struct{}{}, h.enforcement.ResumeConfigEnforcement(ctx, p, c.Param("id"), c.Param("pauseId"))
	})
}
