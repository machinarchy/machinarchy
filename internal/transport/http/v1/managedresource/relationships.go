package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// relationshipRequest says that From depends on To.
type relationshipRequest struct {
	From service.HostRelationshipEndSpec `json:"from"`
	To   service.HostRelationshipEndSpec `json:"to"`
}

// @Summary List Host Relationships
// @Description Declared dependencies between Hosts (ADR-091): all, or those naming one Host at either end.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param host query string false "Host name or ID"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.HostRelationship]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/host-relationships [get]
func (h *Handler) ListHostRelationships(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.HostRelationship], error) {
		return h.hosts.ListHostRelationships(ctx, p, c.QueryParam("host"), resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Declare a Host Relationship
// @Description Says that "from" depends on "to". Each end is a Host, by name or ID, optionally narrowed to one service. A pair already declared or an exceeded bound is refused with 409.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body relationshipRequest true "Request"
// @Success 201 {object} resource.HostRelationship
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/host-relationships [post]
func (h *Handler) CreateHostRelationship(c echo.Context) error {
	var request relationshipRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.HostRelationship, error) {
		return h.hosts.CreateHostRelationship(ctx, p, request.From, request.To)
	})
}

// @Summary Delete a Host Relationship
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Relationship ID"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/host-relationships/{id} [delete]
func (h *Handler) DeleteHostRelationship(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusNoContent, pathID(c, &id), func(ctx context.Context, p domain.Principal) (any, error) {
		return nil, h.hosts.DeleteHostRelationship(ctx, p, id)
	})
}
