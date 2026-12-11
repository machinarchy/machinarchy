package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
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
// @Router /api/v1/managed/compliance-packs [get]
func (h *Handler) ListCompliancePacks(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*compliancePackList, error) {
		packs, err := h.service.ListCompliancePacks(ctx, p)
		if err != nil {
			return nil, err
		}
		return &compliancePackList{Items: packs}, nil
	})
}
