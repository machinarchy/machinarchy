package managedresource

import (
	"context"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
)

// configurationText is a document with the files that it names.
type configurationText struct {
	Document string `json:"document"`
	// Files are those that contentFile: names in the document, each with the
	// name that stands there. File is the name of the document, for the answer.
	Files []importfile.File `json:"files,omitempty"`
	File  string            `json:"file,omitempty"`
}

type configurationCheckRequest struct{ configurationText }

// document is the document with the texts of its files in place.
func (h *Handler) document(p domain.Principal, text configurationText) ([]byte, error) {
	return h.configurations.DocumentWithFiles(p, importfile.File{Name: text.File, Text: text.Document}, text.Files)
}

// @Summary Check a configuration document
// @Description Checks YAML or JSON text as creating a configuration does and answers with the same refusals. Nothing is stored and no host is contacted. Needs inventory:write, as create does; a document with secret references needs an owner session. The files that contentFile: names in it come as files; their text takes the place of contentFile, and a mistake is a 400 that lists all of them with file and line (ADR-132 §1).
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
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		document, err := h.document(p, request.configurationText)
		if err != nil {
			return refusedFile(err)
		}
		return h.configurations.ValidateConfiguration(ctx, p, document)
	})
}
