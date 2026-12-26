package managedresource

import (
	"context"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

type runTemplateRequest struct {
	Name string                   `json:"name"`
	Spec resource.RunTemplateSpec `json:"spec"`
}

type runTemplateCheckRequest struct {
	Spec resource.RunTemplateSpec `json:"spec"`
}

type runTemplateRevisionRequest struct {
	// ExpectedRevision is the latest revision the caller saw.
	ExpectedRevision uint64                   `json:"expectedRevision"`
	Spec             resource.RunTemplateSpec `json:"spec"`
}

// @Summary List run templates
// @Description Names, descriptions and latest revisions; no program or arguments. Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.RunTemplate]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates [get]
func (h *Handler) ListRunTemplates(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.RunTemplate], error) {
		return h.runTemplates.ListRunTemplates(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a run template
// @Description Stores the spec as revision 1 (ADR-106). Nothing runs; the execution setting and allow list are checked when a run is submitted. Needs runs:execute; audited.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body runTemplateRequest true "Request"
// @Success 201 {object} resource.RunTemplate
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates [post]
func (h *Handler) CreateRunTemplate(c echo.Context) error {
	var request runTemplateRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.RunTemplate, error) {
		return h.runTemplates.CreateRunTemplate(ctx, p, request.Name, request.Spec)
	})
}

// @Summary Check a run template
// @Description Checks a spec as creating a template does and answers with the same refusals. Nothing is stored or run, and the execution setting and allow list are not looked at. Needs runs:execute, as create does.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body runTemplateCheckRequest true "Request"
// @Success 200 {object} service.RunTemplateCheck
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates/validate [post]
func (h *Handler) ValidateRunTemplate(c echo.Context) error {
	var request runTemplateCheckRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.RunTemplateCheck, error) {
		return h.runTemplates.ValidateRunTemplate(ctx, p, request.Spec)
	})
}

// @Summary Get a run template
// @Description No program or arguments. Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Run template ID or name"
// @Success 200 {object} resource.RunTemplate
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates/{id} [get]
func (h *Handler) GetRunTemplate(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.RunTemplate, error) {
		return h.runTemplates.GetRunTemplate(ctx, p, c.Param("id"))
	})
}

// @Summary Delete a run template
// @Description Stops new runs from it. Operations keep the name and revision they recorded. Needs runs:execute; audited.
// @Tags Managed
// @Security BearerAuth
// @Param id path string true "Run template ID or name"
// @Success 204
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates/{id} [delete]
func (h *Handler) DeleteRunTemplate(c echo.Context) error {
	return call(c, http.StatusNoContent, nil, func(ctx context.Context, p domain.Principal) (any, error) {
		return nil, h.runTemplates.DeleteRunTemplate(ctx, p, c.Param("id"))
	})
}

// @Summary Publish a run template revision
// @Description Revisions are immutable. Needs runs:execute; audited. A stale expectedRevision is refused with 409.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Run template ID or name"
// @Param request body runTemplateRevisionRequest true "Request"
// @Success 201 {object} resource.RunTemplateRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates/{id}/revisions [post]
func (h *Handler) PublishRunTemplateRevision(c echo.Context) error {
	var request runTemplateRevisionRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.RunTemplateRevision, error) {
		return h.runTemplates.PublishRunTemplateRevision(ctx, p, c.Param("id"), request.ExpectedRevision, request.Spec)
	})
}

// @Summary Get a run template revision
// @Description The program, arguments, default target and limits. Needs runs:execute.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Run template ID or name"
// @Param number path int true "Revision number"
// @Success 200 {object} resource.RunTemplateRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/run-templates/{id}/revisions/{number} [get]
func (h *Handler) GetRunTemplateRevision(c echo.Context) error {
	var number uint64
	return call(c, http.StatusOK, func() (err error) {
		number, err = strconv.ParseUint(c.Param("number"), 10, 63)
		return err
	}, func(ctx context.Context, p domain.Principal) (*resource.RunTemplateRevision, error) {
		return h.runTemplates.GetRunTemplateRevision(ctx, p, c.Param("id"), number)
	})
}
