// Package members provides HTTP handlers and routes for workspace member management.
package members

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Handler handles HTTP requests for workspace member management operations.
type Handler struct {
	service domain.MemberService
}

// SetRoleRequest is the body of a role change.
type SetRoleRequest struct {
	Role string `json:"role" enums:"owner,operator,reader" example:"operator"`
}

// NewHandler creates a member HTTP handler using the provided member service.
func NewHandler(service domain.MemberService) *Handler {
	return &Handler{service: service}
}

// List returns the members of the caller's workspace.
// @Summary List workspace members
// @Description Requires a human workspace owner session. API tokens are refused.
// @Tags Members
// @Produce json
// @Security BearerAuth
// @Success 200 {array} domain.WorkspaceMember
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members [get]
func (h *Handler) List(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	members, err := h.service.List(c.Request().Context(), principal)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, members)
}

// SetRole changes a member's role.
// @Summary Change a member's role
// @Description Requires a human workspace owner session. Takes effect on the member's next request, including for API tokens, whose effective role never exceeds the membership role. A workspace must always keep at least one owner. The change is recorded in the structured server log.
// @Tags Members
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "User ID"
// @Param Machinarchy-Code header string false "Fresh code of the authenticator app, for the owner role (ADR-123). Without it: 403 fresh_code_required, and nothing has changed. A recovery code is refused."
// @Param request body SetRoleRequest true "New role"
// @Success 200 {object} domain.WorkspaceMember
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members/{id}/role [put]
func (h *Handler) SetRole(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return httperr.Status(c, http.StatusBadRequest, "invalid user ID")
	}
	var request SetRoleRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	member, err := h.service.SetRole(c.Request().Context(), principal, id,
		domain.Role(strings.ToLower(strings.TrimSpace(request.Role))))
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, member)
}

// Remove deletes a member's workspace access.
// @Summary Remove a workspace member
// @Description Requires a human workspace owner session. Deletes the membership and the member's API tokens; the account itself is kept. An owner may remove themselves while another owner remains. A workspace must always keep at least one owner. The removal is recorded in the audit trail.
// @Tags Members
// @Produce json
// @Security BearerAuth
// @Param id path int true "User ID"
// @Success 204 "Removed"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members/{id} [delete]
func (h *Handler) Remove(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return httperr.Status(c, http.StatusBadRequest, "invalid user ID")
	}
	if err := h.service.Remove(c.Request().Context(), principal, id); err != nil {
		return respondError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// SetEnvironmentRoleRequest is the body of an environment role change.
type SetEnvironmentRoleRequest struct {
	Role string `json:"role" enums:"operator,reader" example:"operator"`
}

// SetEnvironmentRole gives a member a role in one environment.
// @Summary Set a member's role in one environment
// @Description Requires a human workspace owner session. The effective role in that environment is the higher of the workspace role and this one (ADR-111); it never lowers the workspace role. Owners take none. Recorded in the audit trail.
// @Tags Members
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "User ID"
// @Param environmentId path int true "Environment ID"
// @Param request body SetEnvironmentRoleRequest true "operator or reader"
// @Success 200 {object} domain.WorkspaceMember
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members/{id}/environments/{environmentId}/role [put]
func (h *Handler) SetEnvironmentRole(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, environmentID, ok := ids(c)
	if !ok {
		return httperr.Status(c, http.StatusBadRequest, "invalid user or environment ID")
	}
	var request SetEnvironmentRoleRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	member, err := h.service.SetEnvironmentRole(c.Request().Context(), principal, id, environmentID,
		domain.Role(strings.ToLower(strings.TrimSpace(request.Role))))
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, member)
}

// ClearEnvironmentRole removes a member's role in one environment.
// @Summary Remove a member's role in one environment
// @Description Requires a human workspace owner session. The member keeps the workspace role. Removing a role that is not set changes nothing.
// @Tags Members
// @Produce json
// @Security BearerAuth
// @Param id path int true "User ID"
// @Param environmentId path int true "Environment ID"
// @Success 200 {object} domain.WorkspaceMember
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/members/{id}/environments/{environmentId}/role [delete]
func (h *Handler) ClearEnvironmentRole(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, environmentID, ok := ids(c)
	if !ok {
		return httperr.Status(c, http.StatusBadRequest, "invalid user or environment ID")
	}
	member, err := h.service.ClearEnvironmentRole(c.Request().Context(), principal, id, environmentID)
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, member)
}

func ids(c echo.Context) (userID, environmentID int, ok bool) {
	userID, err := strconv.Atoi(c.Param("id"))
	if err != nil || userID <= 0 {
		return 0, 0, false
	}
	environmentID, err = strconv.Atoi(c.Param("environmentId"))
	return userID, environmentID, err == nil && environmentID > 0
}

var errorMappings = []httperr.Mapping{
	httperr.Map(domain.ErrEnvironmentRoleInvalid, http.StatusBadRequest, ""),
	httperr.Map(domain.ErrEnvironmentNotFound, http.StatusNotFound, "environment not found"),
	httperr.Map(domain.ErrInvalidInput, http.StatusBadRequest, "role must be owner, operator, or reader"),
	httperr.Map(domain.ErrUserNotFound, http.StatusNotFound, "member not found"),
	httperr.Map(domain.ErrLastOwner, http.StatusConflict, "a workspace must keep at least one owner"),
}

// respondError writes err as an API error and logs unexpected ones.
func respondError(c echo.Context, err error) error {
	return httperr.FromError(c, err, errorMappings...)
}
