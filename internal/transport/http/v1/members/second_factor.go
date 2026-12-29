package members

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// SecondFactorHandler removes the second factor of another member.
type SecondFactorHandler struct {
	service domain.SecondFactorService
}

// NewSecondFactorHandler creates the handler over the service.
func NewSecondFactorHandler(service domain.SecondFactorService) *SecondFactorHandler {
	return &SecondFactorHandler{service: service}
}

// RegisterSecondFactorRoutes mounts the route on the authenticated v1 group,
// for owners with a login session.
func RegisterSecondFactorRoutes(v1 *echo.Group, h *SecondFactorHandler) {
	v1.DELETE("/members/:id/second-factor", h.Remove,
		middleware.RequirePermission(domain.PermissionMembersManage), middleware.RequireHuman())
}

// Remove removes another member's second factor.
// @Summary Remove a member's second factor
// @Description For a member who lost the device and the recovery codes. Requires a human workspace owner session, and another account than the caller's (400). Ends every session of that member; the password alone signs in until they set up a new one. The member is mailed when mail is set up.
// @Tags Members
// @Security BearerAuth
// @Param id path int true "User ID"
// @Param Machinarchy-Code header string false "Fresh code of the authenticator app, for every call (ADR-123). Without it: 403 fresh_code_required, and nothing has changed. A recovery code is refused."
// @Success 204 "Removed"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members/{id}/second-factor [delete]
func (h *SecondFactorHandler) Remove(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return httperr.Status(c, http.StatusBadRequest, "invalid user ID")
	}
	if err := h.service.RemoveMemberSecondFactor(c.Request().Context(), principal, id); err != nil {
		return httperr.FromError(c, err,
			httperr.Map(domain.ErrInvalidInput, http.StatusBadRequest, ""),
			httperr.Map(domain.ErrUserNotFound, http.StatusNotFound, "member not found"),
			httperr.Map(domain.ErrNoSecondFactor, http.StatusNotFound, ""))
	}
	return c.NoContent(http.StatusNoContent)
}
