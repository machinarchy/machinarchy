package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// @Summary Trace a config plan to its revision and people
// @Description The revision the plan used and who published it, who requested the plan, every apply of it with its Operations, Hosts and approval decisions, and the audit events that name them. Needs inventory:read and operations:read; audit events need an owner login session. Applied plans can still be traced after their assignment or Configuration is deleted.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Plan ID"
// @Success 200 {object} service.ConfigProvenance
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-plans/{id}/provenance [get]
func (h *Handler) GetConfigPlanProvenance(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigProvenance, error) {
		return h.reports.GetConfigPlanProvenance(ctx, p, id)
	})
}

// @Summary Trace an apply Operation to its revision and people
// @Description Like the provenance of the plan the Operation applied. 404 when the Operation is not a config apply.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} service.ConfigProvenance
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/provenance [get]
func (h *Handler) GetOperationProvenance(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.ConfigProvenance, error) {
		return h.reports.GetOperationProvenance(ctx, p, id)
	})
}

// @Summary Get the drift of a config assignment
// @Description What the latest periodic drift check found, classified as compliant, drift, error (the check could not observe; tried again at the next check), acknowledged (the assignment changed after the check) or checking, with the class of each matched Host and the recent history of checks. Only statuses and error classes are shown. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Success 200 {object} service.ConfigDriftView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/drift [get]
func (h *Handler) GetConfigAssignmentDrift(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.ConfigDriftView, error) {
		return h.drift.GetConfigAssignmentDrift(ctx, p, c.Param("id"))
	})
}

// @Summary Get the drift of a managed host
// @Description What the latest periodic drift checks of the config assignments that match the host found, with the class that needs attention first. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostDrift
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/drift [get]
func (h *Handler) GetHostDrift(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostDrift, error) {
		return h.drift.GetHostDrift(ctx, p, id)
	})
}

// @Summary Explain a managed host
// @Description Why the host is as it is, per config assignment that matches it or planned or applied on it: desired items, last plan, last apply, who made them, and why anything was skipped or failed. Needs inventory:read and operations:read. Changes and messages from the host need runs:execute; the text of the desired items needs it in at least one environment, else textHidden is true and itemNames says what they are about (ADR-132 §4). Audit events need an owner login session.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.Explanation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/explain [get]
func (h *Handler) ExplainHost(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.Explanation, error) {
		return h.reports.ExplainHost(ctx, p, id)
	})
}

// @Summary Explain one item of a config assignment
// @Description Like the host explanation, limited to one item, for each host the assignment matches now or last planned.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Assignment ID or name"
// @Param item path string true "Item ID"
// @Success 200 {object} service.Explanation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-assignments/{id}/items/{item}/explain [get]
func (h *Handler) ExplainConfigItem(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.Explanation, error) {
		return h.reports.ExplainConfigItem(ctx, p, c.Param("id"), c.Param("item"))
	})
}
