package managedresource

import (
	"context"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type groupRequest struct {
	Name string `json:"name"`
	resource.HostGroupSpec
}

// groupUpdateRequest replaces the whole definition; the name is immutable.
type groupUpdateRequest struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
	resource.HostGroupSpec
}

// @Summary List Host Groups
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.HostGroup]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/groups [get]
func (h *Handler) ListGroups(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.HostGroup], error) {
		return h.groups.ListHostGroups(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a Host Group
// @Description A saved selector and/or other groups of the workspace, given by ID or name (ADR-071). A cycle or an exceeded bound is refused.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body groupRequest true "Request"
// @Success 201 {object} resource.HostGroup
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/groups [post]
func (h *Handler) CreateGroup(c echo.Context) error {
	var request groupRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.HostGroup, error) {
		return h.groups.CreateHostGroup(ctx, p, request.Name, request.HostGroupSpec)
	})
}

// @Summary Get a Host Group
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Group ID or name"
// @Success 200 {object} resource.HostGroup
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/groups/{id} [get]
func (h *Handler) GetGroup(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.HostGroup, error) {
		return h.groups.GetHostGroup(ctx, p, c.Param("id"))
	})
}

// @Summary Replace a Host Group definition
// @Description The name is immutable. A stale expectedRevision is refused with 409.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Group ID"
// @Param request body groupUpdateRequest true "Request"
// @Success 200 {object} resource.HostGroup
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/groups/{id} [put]
func (h *Handler) UpdateGroup(c echo.Context) error {
	var id resource.ID
	var request groupUpdateRequest
	// The body is bound first: binding would otherwise see the path parameter.
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.HostGroup, error) {
		return h.groups.UpdateHostGroup(ctx, p, id, request.ExpectedRevision, request.HostGroupSpec)
	})
}

// @Summary Delete a Host Group
// @Description Refused with 409 while another group includes it or the revision is stale.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Group ID"
// @Param revision query int true "Current revision"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/groups/{id} [delete]
func (h *Handler) DeleteGroup(c echo.Context) error {
	var id resource.ID
	var revision uint64
	parseRevision := func() (err error) {
		revision, err = strconv.ParseUint(c.QueryParam("revision"), 10, 64)
		return err
	}
	return call(c, http.StatusNoContent, all(pathID(c, &id), parseRevision), func(ctx context.Context, p domain.Principal) (any, error) {
		return nil, h.groups.DeleteHostGroup(ctx, p, id, revision)
	})
}
