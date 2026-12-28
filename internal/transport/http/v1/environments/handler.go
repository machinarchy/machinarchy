// Package environments provides HTTP handlers and routes for environment management.
package environments

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Handler handles HTTP requests for environment management operations.
type Handler struct {
	repo   domain.EnvironmentStore
	access DefaultAccess
}

// DefaultAccess checks who may choose the access entry that new hosts of an
// environment get, and which one (ADR-128 §7).
type DefaultAccess interface {
	CheckDefaultAccess(ctx context.Context, principal domain.Principal, id string) error
}

// WithDefaultAccess lets owners choose that entry; without it nobody can.
func (h *Handler) WithDefaultAccess(access DefaultAccess) *Handler {
	h.access = access
	return h
}

// checkAccess is nil when the request says nothing about the entry.
func (h *Handler) checkAccess(c echo.Context, principal domain.Principal, id *string) error {
	switch {
	case id == nil:
		return nil
	case h.access == nil:
		return domain.ErrPermissionDenied
	}
	return h.access.CheckDefaultAccess(c.Request().Context(), principal, *id)
}

var errorMappings = []httperr.Mapping{
	httperr.Map(domain.ErrEnvironmentNotFound, http.StatusNotFound, "environment not found"),
	httperr.Map(domain.ErrDefaultAccessGone, http.StatusNotFound, domain.ErrDefaultAccessGone.Error()),
	httperr.Map(resource.ErrAccessProfileNotFound, http.StatusNotFound, domain.ErrDefaultAccessGone.Error()),
	{Target: service.ErrAccessProfileOwnerRequired, Status: http.StatusForbidden, Code: httperr.CodePermissionDenied, Message: "only the workspace owner, signed in, can choose the access entry of an environment"},
	{Target: domain.ErrEnvironmentUnprotectOwnerOnly, Status: http.StatusForbidden, Code: httperr.CodePermissionDenied, Message: domain.ErrEnvironmentUnprotectOwnerOnly.Error()},
	{Target: domain.ErrEnvironmentAlreadyExists, Status: http.StatusConflict, Code: httperr.CodeAlreadyExists, Message: "an environment with this name already exists"},
}

// respondError writes err as an API error and logs unexpected ones.
func respondError(c echo.Context, err error) error {
	return httperr.FromError(c, err, errorMappings...)
}

// NewHandler creates an environment HTTP handler using the provided environment store.
func NewHandler(r domain.EnvironmentStore) *Handler {
	return &Handler{repo: r}
}

// EnvSavePayload defines the JSON request schema for environment mutations.
type EnvSavePayload struct {
	Name        string `json:"name" binding:"required" example:"production"`
	Description string `json:"description" example:"Primary cluster management environment"`
	// Protected is optional: absent keeps the current value (false on create).
	// Only the workspace owner may set it to false on a protected environment.
	Protected *bool `json:"protected,omitempty"`
	// AccessProfileID is optional: the access entry that a new host gets when an
	// import names none for it. Absent keeps the current one, "" takes it away.
	// Only an owner in a login session may send it, and never for an entry with a
	// password.
	AccessProfileID *string `json:"accessProfileId,omitempty"`
}

// Create godoc
// @Summary Create an environment
// @Tags Environments
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body EnvSavePayload true "Environment details"
// @Success 201 {object} domain.Environment
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/v1/environments [post]
func (h *Handler) Create(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	var body EnvSavePayload
	if err := jsonbody.Decode(c, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		return jsonbody.Write(c, err, "invalid environment request")
	}

	if err := h.checkAccess(c, principal, body.AccessProfileID); err != nil {
		return respondError(c, err)
	}

	env := &domain.Environment{WorkspaceID: principal.WorkspaceID, Name: strings.TrimSpace(body.Name), Description: strings.TrimSpace(body.Description), Protected: body.Protected != nil && *body.Protected}
	if body.AccessProfileID != nil {
		env.AccessProfileID = *body.AccessProfileID
	}
	if err := h.repo.CreateEnvironment(c.Request().Context(), env); err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, env)
}

// List godoc
// @Summary List environments
// @Tags Environments
// @Produce json
// @Security BearerAuth
// @Success 200 {array} domain.Environment
// @Failure 401 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/v1/environments [get]
func (h *Handler) List(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	list, err := h.repo.ListEnvironments(c.Request().Context(), principal.WorkspaceID)
	if err != nil {
		return respondError(c, err)
	}
	if principal.Scoped() { // a token limited to some environments sees only those (ADR-111 §5)
		visible := list[:0:0]
		for _, environment := range list {
			if principal.SeesEnvironment(environment.ID) {
				visible = append(visible, environment)
			}
		}
		list = visible
	}
	return c.JSON(http.StatusOK, list)
}

// Update godoc
// @Summary Update an environment
// @Tags Environments
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path int true "Environment ID"
// @Param request body EnvSavePayload true "Updated environment details"
// @Success 200 {object} domain.Environment
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/v1/environments/{id} [put]
func (h *Handler) Update(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		return httperr.Status(c, http.StatusBadRequest, "invalid environment ID")
	}

	var body EnvSavePayload
	if err := jsonbody.Decode(c, &body); err != nil || strings.TrimSpace(body.Name) == "" {
		return jsonbody.Write(c, err, "invalid environment request")
	}

	if err := h.checkAccess(c, principal, body.AccessProfileID); err != nil {
		return respondError(c, err)
	}

	// The store compares with the protection it holds at the moment of the
	// write: one made meanwhile must not be undone.
	env, err := h.repo.UpdateEnvironment(c.Request().Context(), domain.EnvironmentChange{
		ID: id, WorkspaceID: principal.WorkspaceID, Name: strings.TrimSpace(body.Name), Description: strings.TrimSpace(body.Description),
		Protected: body.Protected, AccessProfileID: body.AccessProfileID, MayUnprotect: principal.Role.Allows(domain.PermissionEnvironmentsUnprotect)})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, env)
}

// Delete godoc
// @Summary Delete an environment
// @Tags Environments
// @Produce json
// @Security BearerAuth
// @Param id path int true "Environment ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/v1/environments/{id} [delete]
func (h *Handler) Delete(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id < 1 {
		return httperr.Status(c, http.StatusBadRequest, "invalid environment ID")
	}

	if err := h.repo.DeleteEnvironment(c.Request().Context(), principal.WorkspaceID, id); err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"message": "Environment structure removed successfully"})
}
