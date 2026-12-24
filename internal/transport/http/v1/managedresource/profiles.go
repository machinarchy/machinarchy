package managedresource

import (
	"context"
	"fmt"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

type profileRequest struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description,omitempty"`
	Spec        resource.AccessProfileSpec `json:"spec"`
	// GenerateKey has the server make the profile's SSH key (ADR-108 §1). The
	// spec then names no credential.
	GenerateKey bool `json:"generateKey,omitempty"`
}
type profileRotateRequest struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
	// SecretVersion 0 selects the secret's newest version that is not retired.
	SecretVersion uint64 `json:"secretVersion,omitempty"`
	// GenerateKey adds a generated key as a new secret version and returns its
	// public key; the profile does not move (ADR-108 §3). It takes no
	// secretVersion.
	GenerateKey bool `json:"generateKey,omitempty"`
}
type profileUpdateRequest struct {
	ExpectedRevision uint64                     `json:"expectedRevision"`
	Spec             resource.AccessProfileSpec `json:"spec"`
}

// @Summary List Access Profiles
// @Description Returns SecretRefs only, never secret values.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.AccessProfile]
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles [get]
func (h *Handler) ListProfiles(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.AccessProfile], error) {
		return h.profiles.ListAccessProfiles(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create an Access Profile
// @Description Workspace owner only.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body profileRequest true "Request"
// @Success 201 {object} service.AccessProfileCreated
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles [post]
func (h *Handler) CreateProfile(c echo.Context) error {
	var request profileRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.AccessProfileCreated, error) {
		if request.GenerateKey {
			return h.profiles.CreateAccessProfileWithKey(ctx, p, request.Name, request.Description, request.Spec)
		}
		profile, err := h.profiles.CreateAccessProfile(ctx, p, request.Name, request.Description, request.Spec)
		if err != nil {
			return nil, err
		}
		return &service.AccessProfileCreated{AccessProfile: *profile}, nil
	})
}

// @Summary Get an Access Profile with its current spec
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Access Profile ID"
// @Success 200 {object} service.AccessProfileView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles/{id} [get]
func (h *Handler) GetProfile(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.AccessProfileView, error) {
		return h.profiles.GetAccessProfile(ctx, p, id)
	})
}

// @Summary Create a new Access Profile revision
// @Description Workspace owner only.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Access Profile ID"
// @Param request body profileUpdateRequest true "Request"
// @Success 201 {object} resource.AccessProfileRevision
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles/{id} [put]
func (h *Handler) UpdateProfile(c echo.Context) error {
	var id resource.ID
	var request profileUpdateRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.AccessProfileRevision, error) {
		return h.profiles.UpdateAccessProfile(ctx, p, id, request.ExpectedRevision, request.Spec)
	})
}

// @Summary Pin an Access Profile to another version of its secret
// @Description Workspace owner only (ADR-064). Creates a new profile revision; secretVersion 0 means the newest non-retired version.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Access Profile ID"
// @Param request body profileRotateRequest true "Request"
// @Success 201 {object} resource.AccessProfileRevision "or service.GeneratedProfileKey when generateKey is set"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles/{id}/rotate-credential [post]
func (h *Handler) RotateProfileCredential(c echo.Context) error {
	var id resource.ID
	var request profileRotateRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (any, error) {
		if request.GenerateKey {
			if request.SecretVersion != 0 {
				return nil, fmt.Errorf("%w: generateKey takes no secretVersion", resource.ErrInvalidResource)
			}
			return h.profiles.GenerateAccessProfileKey(ctx, p, id, request.ExpectedRevision)
		}
		return h.profiles.RotateAccessProfileCredential(ctx, p, id, request.ExpectedRevision, request.SecretVersion)
	})
}

// @Summary Delete an Access Profile
// @Description Owner only; refused with 409 while a host is bound to it.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Access Profile ID"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/access-profiles/{id} [delete]
func (h *Handler) DeleteProfile(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusNoContent, pathID(c, &id), func(ctx context.Context, p domain.Principal) (any, error) {
		return nil, h.profiles.DeleteAccessProfile(ctx, p, id)
	})
}
