// Package rights serves who may do what (ADR-131 §4).
package rights

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Handler answers GET /api/v1/rights.
type Handler struct {
	rights      *service.RightsService
	runRequests bool
}

// NewHandler creates the handler.
func NewHandler(rights *service.RightsService) *Handler { return &Handler{rights: rights} }

// WithRunRequests says that people can ask an owner for a command here.
func (h *Handler) WithRunRequests(on bool) *Handler {
	h.runRequests = on
	return h
}

// RegisterRoutes mounts /rights for everybody who is signed in; the service
// decides whose lines they see.
func RegisterRoutes(v1 *echo.Group, h *Handler) {
	v1.GET("/rights", h.List, middleware.RequirePermission(domain.PermissionInventoryRead))
}

// May is one line of what a role may do.
type May struct {
	Text  string      `json:"text"`
	Needs domain.Role `json:"needs" enums:"owner,operator,reader"`
	// Where is "workspace", "somewhere" (one environment is enough) or
	// "environments" (every environment of the hosts concerned).
	Where domain.RightsWhere `json:"where" enums:"workspace,somewhere,environments"`
}

// Response is a page of who may do what, and what each role may do.
type Response struct {
	Items      []domain.RightsSubject `json:"items"`
	NextCursor string                 `json:"nextCursor,omitempty"`
	May        []May                  `json:"may"`
}

// List says who may do what.
//
// @Summary Who may do what
// @Description A signed-in owner sees every member and API token; everybody else sees their own line. A token limited to some environments or to imports cannot call it.
// @Tags Auth
// @Produce json
// @Security BearerAuth
// @Param who query string false "Only the member or token of this name"
// @Param environment query string false "Only the roles in this environment"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, default 100, at most 500"
// @Success 200 {object} Response
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/rights [get]
func (h *Handler) List(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	query := domain.RightsQuery{Who: c.QueryParam("who"), Environment: c.QueryParam("environment"), Cursor: c.QueryParam("cursor")}
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return httperr.BadRequest(c, "limit must be a positive number")
		}
		query.Limit = limit
	}
	items, next, err := h.rights.List(c.Request().Context(), principal, query)
	if err != nil {
		return httperr.FromError(c, err, httperr.Map(domain.ErrRightsOfOthers, http.StatusForbidden, ""))
	}
	response := Response{Items: items, NextCursor: next, May: []May{}}
	if response.Items == nil {
		response.Items = []domain.RightsSubject{}
	}
	for _, line := range domain.RightsShown(h.runRequests) {
		response.May = append(response.May, May{Text: line.Text, Needs: line.Needs, Where: line.Where})
	}
	return c.JSON(http.StatusOK, response)
}
