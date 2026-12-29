// Package tokens provides HTTP handlers and routes for API token management.
package tokens

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
	"github.com/machinarchy/machinarchy/internal/transport/http/listpage"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Handler handles HTTP requests for API token management operations.
type Handler struct {
	service domain.APITokenService
}

// CreateRequest represents the payload required to create an API token.
type CreateRequest struct {
	Name           string `json:"name" example:"ci-deploy"`
	Role           string `json:"role" enums:"operator,reader" example:"reader"`
	ExpiresInHours int    `json:"expiresInHours,omitempty" example:"720"`
	// Environments limits the token to these environments (ADR-111 §5). Empty
	// means every environment. Each entry's role defaults to the token's role
	// and cannot be above it. Cannot be changed after creation.
	Environments []domain.TokenEnvironment `json:"environments,omitempty"`
	// Only limits the token to one kind of work: "import" makes the list of an
	// import, saves it and reads imports, with the rights of an operator, and can
	// call no other route. It needs the role operator. Cannot be changed later.
	Only string `json:"only,omitempty" enums:"import"`
}

// NewHandler creates an API token HTTP handler using the provided token service.
func NewHandler(service domain.APITokenService) *Handler {
	return &Handler{service: service}
}

// Create issues a workspace-scoped API token. The plaintext token is returned
// once and is not stored by the server.
// @Summary Create an API token
// @Description Requires a human workspace owner session. Tokens are limited to operator or reader, may be limited to a list of environments or to imports (fixed after creation), and their effective access cannot exceed the owner's current workspace membership role. Plaintext is returned only in this response.
// @Tags API tokens
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body CreateRequest true "Token name, role, and lifetime"
// @Success 201 {object} domain.IssuedAPIToken
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/tokens [post]
func (h *Handler) Create(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	var request CreateRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	token, err := h.service.Create(c.Request().Context(), principal, domain.NewAPIToken{
		Name: request.Name, Role: domain.Role(strings.ToLower(strings.TrimSpace(request.Role))),
		ExpiresInHours: request.ExpiresInHours, Environments: normalizeEnvironments(request.Environments), Only: request.Only})
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, token)
}

// List returns token metadata for the authenticated user's workspace.
// @Summary List API tokens
// @Description Requires a human workspace owner session. Returns metadata for tokens created by the current user, newest first; plaintext secrets are never returned. When there are more, the header X-Next-Cursor holds the cursor of the next page. A token is deleted 90 days after it expired or was revoked.
// @Tags API tokens
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "X-Next-Cursor of the previous page"
// @Param limit query int false "Page size (default 100, maximum 500)"
// @Success 200 {array} domain.APIToken
// @Header 200 {string} X-Next-Cursor "Cursor of the next page; absent on the last"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/tokens [get]
func (h *Handler) List(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	limit, err := listpage.Limit(c.QueryParam("limit"))
	if err != nil {
		return httperr.BadRequest(c, err.Error())
	}
	tokens, next, err := h.service.List(c.Request().Context(), principal, c.QueryParam("cursor"), limit)
	if err != nil {
		return respondError(c, err)
	}
	if next != "" {
		c.Response().Header().Set(listpage.NextCursorHeader, next)
	}
	return c.JSON(http.StatusOK, tokens)
}

// Revoke disables an API token immediately.
// @Summary Revoke an API token
// @Description Requires a human workspace owner session. The revoked token is rejected on its next request.
// @Tags API tokens
// @Produce json
// @Security BearerAuth
// @Param id path int true "API token ID"
// @Success 200 {object} map[string]string
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/tokens/{id} [delete]
func (h *Handler) Revoke(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		return httperr.Status(c, http.StatusBadRequest, "invalid token ID")
	}
	if err := h.service.Revoke(c.Request().Context(), principal, id); err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"message": "API token revoked"})
}

// normalizeEnvironments lower-cases the roles so "Operator" is read as operator.
func normalizeEnvironments(items []domain.TokenEnvironment) []domain.TokenEnvironment {
	for i := range items {
		items[i].Role = domain.Role(strings.ToLower(strings.TrimSpace(string(items[i].Role))))
	}
	return items
}

var errorMappings = []httperr.Mapping{
	httperr.Map(domain.ErrInvalidInput, http.StatusBadRequest, "invalid API token request"),
	{Target: domain.ErrAPITokenAlreadyExists, Status: http.StatusConflict, Code: httperr.CodeAlreadyExists, Message: "an API token with that name already exists"},
	httperr.Map(domain.ErrAPITokenNotFound, http.StatusNotFound, "API token not found"),
}

// respondError writes err as an API error and logs unexpected ones.
func respondError(c echo.Context, err error) error {
	return httperr.FromError(c, err, errorMappings...)
}
