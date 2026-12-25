package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/service"
)

type configurationCheckRequest struct {
	Document string `json:"document"`
}

// @Summary Check a configuration document
// @Description Checks YAML or JSON text as creating a configuration does and answers with the same refusals. Nothing is stored and no host is contacted. Needs inventory:write, as create does; a document with secret references needs an owner session.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body configurationCheckRequest true "Request"
// @Success 200 {object} service.ConfigurationCheck
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/configurations/validate [post]
func (h *Handler) ValidateConfiguration(c echo.Context) error {
	var request configurationCheckRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.ConfigurationCheck, error) {
		return h.configurations.ValidateConfiguration(ctx, p, []byte(request.Document))
	})
}
