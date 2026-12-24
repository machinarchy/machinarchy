package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

type compliancePackList struct {
	Items []resource.CompliancePack `json:"items"`
}

// @Summary List compliance baseline packs
// @Description The built-in packs, each with its checks and its configuration document (ADR-093). Needs inventory:read. Nothing is assigned or applied.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Success 200 {object} compliancePackList
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/compliance-packs [get]
func (h *Handler) ListCompliancePacks(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*compliancePackList, error) {
		packs, err := h.configurations.ListCompliancePacks(ctx, p)
		if err != nil {
			return nil, err
		}
		return &compliancePackList{Items: packs}, nil
	})
}

// @Summary Report compliance with a baseline pack
// @Description Pass, fail or unknown per Host and check, with the drift check behind each item, and counts per environment over every selected Host (ADR-093). Computed when read: it stores nothing and contacts no Host. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param pack query string true "Pack name"
// @Param environment query int false "Environment ID; not together with host"
// @Param host query string false "Host ID; not together with environment"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Hosts per page, at most 100"
// @Success 200 {object} service.ComplianceReport
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/compliance-report [get]
func (h *Handler) GetComplianceReport(c echo.Context) error {
	query := service.ComplianceQuery{Pack: c.QueryParam("pack"), HostID: resource.ID(c.QueryParam("host")),
		After: resource.ID(c.QueryParam("cursor"))}
	return call(c, http.StatusOK, all(queryInt(c, "environment", &query.EnvironmentID), queryInt(c, "limit", &query.Limit)),
		func(ctx context.Context, p domain.Principal) (*service.ComplianceReport, error) {
			return h.reports.GetComplianceReport(ctx, p, query)
		})
}
