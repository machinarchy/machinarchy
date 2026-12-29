package managedresource

import (
	"context"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
)

// filesPage is one page of the files that configurations name.
type filesPage struct {
	Items      []service.FileEntry `json:"items"`
	NextCursor string              `json:"nextCursor,omitempty"`
}

// @Summary List the files that configurations name
// @Description One line for each path and configuration, with the version in each environment, how many hosts have it and what the latest checks found. Read from configurations, assignments and checks; no text. Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param host query string false "Only the files of this host (ID)"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, default 100, at most 500"
// @Success 200 {object} filesPage
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/files [get]
func (h *Handler) ListFiles(c echo.Context) error {
	query := service.FileQuery{Host: resource.ID(c.QueryParam("host")), Cursor: c.QueryParam("cursor")}
	if raw := c.QueryParam("limit"); raw != "" {
		limit, err := strconv.Atoi(raw)
		if err != nil || limit <= 0 {
			return httperr.BadRequest(c, "limit must be a positive number")
		}
		query.Limit = limit
	}
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*filesPage, error) {
		items, next, err := h.reports.ListFiles(ctx, p, query)
		if err != nil {
			return nil, err
		}
		if items == nil {
			items = []service.FileEntry{}
		}
		return &filesPage{Items: items, NextCursor: next}, nil
	})
}

// @Summary Show one file
// @Description The path in every configuration that names it now or in an assigned version: where it is, the versions in which it changed with who and the commit, and its text. The text needs runs:execute in at least one environment, else textHidden is true (ADR-132 §4). Needs inventory:read and operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param path query string true "Path of the file on the hosts"
// @Success 200 {object} service.File
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/files/entry [get]
func (h *Handler) ShowFile(c echo.Context) error {
	path := c.QueryParam("path")
	if path == "" {
		return httperr.BadRequest(c, "name the file with ?path=")
	}
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*service.File, error) {
		return h.reports.ShowFile(ctx, p, path)
	})
}
