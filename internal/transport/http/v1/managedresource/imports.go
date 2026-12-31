package managedresource

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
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
	// ExpectHash is the hash of the list that was looked at. A save needs it.
	ExpectHash string `json:"expectHash,omitempty"`
	// ConfirmEnvironment names the protected environments that may be changed.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	// Source is the Git commit that the files came from (ADR-090). The server
	// keeps it as the caller says and never contacts Git.
	Source *resource.ConfigSource `json:"source,omitempty"`
}

// importRollbackRequest brings the file of an earlier number in again.
type importRollbackRequest struct {
	// To is the number whose file is brought in.
	To uint64 `json:"to"`
	// ValidateOnly makes the list and saves nothing.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ExpectHash is the hash of the list that was looked at. A save needs it.
	ExpectHash string `json:"expectHash,omitempty"`
	// ConfirmEnvironment names the protected environments that may be changed.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// importRefusal is an httperr.Body with everything that is wrong in the file.
type importRefusal struct {
	Error    string               `json:"error"`
	Code     string               `json:"code"`
	Mistakes []importfile.Mistake `json:"mistakes"`
}

// importConflict is an httperr.Body with the list as it is now. It has none
// when only the name of a protected environment is missing.
type importConflict struct {
	Error string                `json:"error"`
	Code  string                `json:"code"`
	List  *service.ImportResult `json:"list,omitempty"`
}

// @Summary Import a file
// @Description Reads a file with environments, hosts, run templates, configurations and assignments (ADR-128) together with the files that it names, and compares it with what the server has. With validateOnly it answers with the list of what is new and changed, and saves nothing. A save sends the hash of that list as expectHash and is all or nothing: when anything changed since, it is a 409 with the new list. It gets the next number of the import. What is not in the file any more is listed as "left" and stays; no server is reached. A 400 lists everything that is wrong at once, each with its file and line: mistakes, unknown names, things of another import, and rights that are missing.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body importRequest true "Request"
// @Success 200 {object} service.ImportResult "The list, or a save that changes nothing"
// @Success 201 {object} service.ImportResult "Saved as the next number"
// @Failure 400 {object} importRefusal
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} importConflict
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports [post]
func (h *Handler) Import(c echo.Context) error {
	var request importRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		result, err := h.imports.Import(ctx, p, service.ImportRequest{File: request.File, Files: request.Files, ValidateOnly: request.ValidateOnly,
			ExpectHash: request.ExpectHash, ConfirmEnvironment: request.ConfirmEnvironment, Source: request.Source})
		return importAnswer(result, err)
	})
}

// @Summary Go back to an earlier number of an import
// @Description Brings the file of that number in again, as a new number, with the same list and the same rules as an import: first validateOnly, then the hash of the list as expectHash. What was added since then stays, and is listed as "left". The server keeps the last 10 files; an older number is a 409. Needs the right to read that file (runs:execute) and to change each thing.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Import ID or name"
// @Param request body importRollbackRequest true "Request"
// @Success 200 {object} service.ImportResult "The list, or a save that changes nothing"
// @Success 201 {object} service.ImportResult "Saved as the next number"
// @Failure 400 {object} importRefusal
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} importConflict
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports/{id}/rollback [post]
func (h *Handler) RollbackImport(c echo.Context) error {
	var request importRollbackRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		result, err := h.imports.Rollback(ctx, p, c.Param("id"), request.To, service.ImportRequest{ValidateOnly: request.ValidateOnly,
			ExpectHash: request.ExpectHash, ConfirmEnvironment: request.ConfirmEnvironment})
		return importAnswer(result, err)
	})
}

// importRemoveRequest takes an import back.
type importRemoveRequest struct {
	// ValidateOnly makes the list and removes nothing.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ExpectHash is the hash of the list that was looked at. A removal needs it.
	ExpectHash string `json:"expectHash,omitempty"`
	// ConfirmEnvironment names the protected environments that may be changed.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// importRemovalConflict is an httperr.Body with the list as it is now. It has
// none when a run has not ended or the name of a protected environment is missing.
type importRemovalConflict struct {
	Error string                 `json:"error"`
	Code  string                 `json:"code"`
	List  *service.ImportRemoval `json:"list,omitempty"`
}

// @Summary Take an import back
// @Description Deletes what the import brought, and the import with its numbers and files. What was there before the import stays, and so does what something else uses: a line with "stays" says why. With validateOnly it answers with that list and deletes nothing. A removal sends the hash of the list as expectHash and is all or nothing: when anything changed since, or a run on one of the hosts has not ended, it is a 409. It needs the right to delete each thing. No server is reached: files and programs stay on it.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Import ID or name"
// @Param request body importRemoveRequest true "Request"
// @Success 200 {object} service.ImportRemoval "The list, or what was removed"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} importRemovalConflict
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports/{id}/remove [post]
func (h *Handler) RemoveImport(c echo.Context) error {
	var request importRemoveRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (any, error) {
		result, err := h.imports.Remove(ctx, p, c.Param("id"), service.ImportRemovalRequest{ValidateOnly: request.ValidateOnly,
			ExpectHash: request.ExpectHash, ConfirmEnvironment: request.ConfirmEnvironment})
		var changed *service.ImportRemovalChangedError
		var running *service.ImportRunningError
		switch {
		case errors.As(err, &changed):
			return withStatus{status: http.StatusConflict, body: importRemovalConflict{Error: changed.Error(), Code: httperr.CodeConflict, List: changed.List}}, nil
		case errors.As(err, &running):
			return withStatus{status: http.StatusConflict, body: importRemovalConflict{Error: running.Error(), Code: httperr.CodeConflict}}, nil
		case err != nil:
			return nil, err
		}
		return result, nil
	})
}

// importAnswer puts what a refused import has to say into its body.
func importAnswer(result *service.ImportResult, err error) (any, error) {
	var changed *service.ImportListChangedError
	if errors.As(err, &changed) {
		return withStatus{status: http.StatusConflict, body: importConflict{Error: changed.Error(), Code: httperr.CodeConflict, List: changed.List}}, nil
	}
	if err != nil {
		return refusedFile(err)
	}
	if result.Changes && !result.ValidateOnly {
		return withStatus{status: http.StatusCreated, body: result}, nil
	}
	return result, nil
}

// refusedFile lists everything that is wrong in a file.
func refusedFile(err error) (any, error) {
	var refused *service.ImportRefusedError
	if errors.As(err, &refused) {
		return withStatus{status: http.StatusBadRequest, body: importRefusal{Error: refused.Error(), Code: httperr.CodeInvalidRequest, Mistakes: refused.Mistakes}}, nil
	}
	return nil, err
}

// @Summary List imports
// @Description Names with the last number, who saved it and when. With kind and thing it lists only the imports that these things belong to, without pages: holds says which of them each import has, and a thing without an import is in none. Needs inventory:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Param kind query string false "With thing: what the things are" Enums(env, host, template, config, assignment)
// @Param thing query []string false "ID of a thing, at most 100" collectionFormat(multi)
// @Success 200 {object} resource.Page[service.ImportOfThings]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports [get]
func (h *Handler) ListImports(c echo.Context) error {
	var limit int
	if kind, things := c.QueryParam("kind"), c.QueryParams()["thing"]; kind != "" || len(things) > 0 {
		return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.Page[service.ImportOfThings], error) {
			return h.imports.ImportsOf(ctx, p, kind, things)
		})
	}
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.Import], error) {
		return h.imports.ListImports(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Get an import
// @Description The last number and everything that belongs to the import now. Needs inventory:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Import ID or name"
// @Success 200 {object} service.ImportDetail
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports/{id} [get]
func (h *Handler) GetImport(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.ImportDetail, error) {
		return h.imports.GetImport(ctx, p, c.Param("id"))
	})
}

// @Summary List the numbers of an import
// @Description Newest first: who saved it, when, and how many things were new and changed. Needs inventory:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Import ID or name"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.ImportNumber]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports/{id}/numbers [get]
func (h *Handler) ListImportNumbers(c echo.Context) error {
	var limit int
	var before uint64
	return call(c, http.StatusOK, all(queryInt(c, "limit", &limit), func() (err error) {
		if cursor := c.QueryParam("cursor"); cursor != "" {
			before, err = strconv.ParseUint(cursor, 10, 63)
		}
		return err
	}), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.ImportNumber], error) {
		return h.imports.ListImportNumbers(ctx, p, c.Param("id"), before, limit)
	})
}

// @Summary Get one number of an import
// @Description With the file, the files beside it and the list, as long as they are kept: the last 10 numbers. The file holds the programs of templates, so it needs runs:execute; without it, textHidden is true. Who may run commands in some environments only sees it when everything in it stands in them.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Import ID or name"
// @Param number path int true "Number"
// @Success 200 {object} service.ImportNumberDetail
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/imports/{id}/numbers/{number} [get]
func (h *Handler) GetImportNumber(c echo.Context) error {
	var number uint64
	return call(c, http.StatusOK, func() (err error) {
		number, err = strconv.ParseUint(c.Param("number"), 10, 63)
		return err
	}, func(ctx context.Context, p domain.Principal) (*service.ImportNumberDetail, error) {
		return h.imports.GetImportNumber(ctx, p, c.Param("id"), number)
	})
}

// @Summary Export an import file
// @Description Writes the file of an import from what the server has now, and without a name everything (ADR-128). Bringing it in again changes nothing. With folder, the texts of files stand in files of their own. leftOut names what a file cannot say, with the reason; notes speak of what is never in it, such as secrets and SSH keys. The file holds the programs of templates and the texts of configurations, so it needs runs:execute.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param name query string false "Import ID or name; without it everything"
// @Param folder query bool false "Put the texts of files into files of their own"
// @Success 200 {object} service.ImportExport
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/export [get]
func (h *Handler) Export(c echo.Context) error {
	var folder bool
	return call(c, http.StatusOK, queryFlag(c, "folder", &folder), func(ctx context.Context, p domain.Principal) (*service.ImportExport, error) {
		return h.imports.Export(ctx, p, c.QueryParam("name"), folder)
	})
}
