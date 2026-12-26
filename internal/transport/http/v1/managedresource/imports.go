package managedresource

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// importRequest is an import file with the files that it names. The names are
// only names: the server opens nothing.
type importRequest struct {
	File importfile.File `json:"file"`
	// Files are those that file: and contentFile: name, each with the name
	// that stands there.
	Files []importfile.File `json:"files,omitempty"`
	// ValidateOnly makes the list and saves nothing.
	ValidateOnly bool `json:"validateOnly,omitempty"`
}

// importRefusal is an httperr.Body with everything that is wrong in the file.
type importRefusal struct {
	Error    string               `json:"error"`
	Code     string               `json:"code"`
	Mistakes []importfile.Mistake `json:"mistakes"`
}

var errImportOnlyLists = fmt.Errorf("%w: this server makes the list of an import and cannot save one yet; send validateOnly: true", domain.ErrInvalidInput)

// @Summary List what an import file would change
// @Description Reads a file with environments, hosts, run templates, configurations and assignments (ADR-128) together with the files that it names, and compares it with what the server has. Nothing is saved and no server is reached; validateOnly must be true. A 400 lists everything that is wrong at once, each with its file and line: mistakes, unknown names, and rights that are missing.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body importRequest true "Request"
// @Success 200 {object} service.ImportResult
// @Failure 400 {object} importRefusal
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports [post]
func (h *Handler) Import(c echo.Context) error {
	var request importRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		if !request.ValidateOnly {
			return nil, errImportOnlyLists
		}
		result, err := h.imports.Import(ctx, p, service.ImportRequest{File: request.File, Files: request.Files, ValidateOnly: true})
		var refused *service.ImportRefusedError
		if errors.As(err, &refused) {
			return withStatus{http.StatusBadRequest, importRefusal{Error: refused.Error(), Code: httperr.CodeInvalidRequest, Mistakes: refused.Mistakes}}, nil
		}
		return result, err
	})
}
