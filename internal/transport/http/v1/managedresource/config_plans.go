package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// @Summary List config plans
// @Description Newest first, without Hosts, items or changes: counts only, and whether the plan was applied. Read a plan for its Hosts and items, and its provenance for its applies, older ones included. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param assignmentId query string false "Only the plans of this assignment"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ConfigPlanSummary]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/config-plans [get]
func (h *Handler) ListConfigPlans(c echo.Context) error {
	filter := resource.ConfigPlanListFilter{AssignmentID: resource.ID(c.QueryParam("assignmentId")), After: c.QueryParam("cursor")}
	return call(c, http.StatusOK, queryInt(c, "limit", &filter.Limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ConfigPlanSummary], error) {
		return h.plans.ListConfigPlans(ctx, p, filter)
	})
}
