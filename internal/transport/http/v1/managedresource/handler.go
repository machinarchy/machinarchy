// Package managedresource serves /api/v1/managed: managed Hosts, Access
// Profiles and Operations. Authorization is enforced by the application
// service; every error uses the httperr format.
package managedresource

import (
	"context"
	"fmt"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

type hostRequest struct {
	Name string `json:"name"`
	// EnvironmentID is optional; absent means the workspace's default environment.
	EnvironmentID int               `json:"environmentId,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	Spec          resource.HostSpec `json:"spec"`
}
type hostBatchRequest struct {
	ValidateOnly bool          `json:"validateOnly,omitempty"`
	Hosts        []hostRequest `json:"hosts"`
}
type hostUpdateRequest struct {
	// EnvironmentID is optional; absent means the host stays where it is.
	EnvironmentID int               `json:"environmentId,omitempty"`
	Revision      uint64            `json:"revision"`
	Generation    uint64            `json:"generation"`
	Spec          resource.HostSpec `json:"spec"`
	// ConfirmEnvironment names the protected environment(s) the host is in or
	// moves to: a name or a list of names.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}
type labelsRequest struct {
	Revision uint64            `json:"revision"`
	Labels   map[string]string `json:"labels"`
}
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

// operationRequest targets explicit hostIds, or a rule (selector, include,
// exclude, all) resolved at submission. expectTargetsHash, from a preview,
// makes the submission fail with 409 targets_changed if the set differs.
// task says what runs (ADR-081).
type operationRequest struct {
	HostIDs           []resource.ID      `json:"hostIds,omitempty"`
	Targets           *domain.TargetRule `json:"targets,omitempty"`
	ExpectTargetsHash string             `json:"expectTargetsHash,omitempty"`
	Task              resource.TaskSpec  `json:"task"`
	// Template builds the task from a run template, in place of task (ADR-106).
	// Without hostIds and targets it runs on the template's default target.
	Template    *service.TemplateRun `json:"template,omitempty"`
	Concurrency int                  `json:"concurrency,omitempty"`
	Retry       *resource.RetrySpec  `json:"retry,omitempty"`
	// RetryOf records that this run repeats a finished one: every host must
	// have been its target and not have succeeded, and the task must be the
	// same program or the same capability input.
	RetryOf resource.ID `json:"retryOf,omitempty"`
	Reason  string      `json:"reason,omitempty"` // why, one line of at most 200 characters; shown as the arguments are
	// ConfirmEnvironment names every protected environment the targets are in
	// (a name or a list); a missing one is refused with 409.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}

// idempotencyHeader names a submit request so that repeating it is safe.
const idempotencyHeader = "Idempotency-Key"

// trustRequest approves SSH host keys for a Host.
type trustRequest struct {
	// Generation is the Host spec generation the caller reviewed.
	Generation uint64 `json:"generation"`
	// Fingerprints are the exact SHA256:… fingerprints to trust, normally the
	// Host's status.observedHostKeys as reviewed.
	Fingerprints []string `json:"fingerprints"`
	// Replace must be set to change keys the Host already trusts.
	Replace bool `json:"replace,omitempty"`
	// ConfirmEnvironment names the host's environment when it is protected.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty"`
}
type previewRequest struct {
	Targets domain.TargetRule `json:"targets"`
}

// call runs one use case: it resolves the principal, lets parse read the
// request, and writes either the result with status or a mapped error.
func call[T any](c echo.Context, status int, parse func() error, run func(context.Context, domain.Principal) (T, error)) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	if parse != nil {
		if err := parse(); err != nil {
			return jsonbody.Write(c, err, "")
		}
	}
	result, err := run(c.Request().Context(), principal)
	if err != nil {
		return httperr.FromError(c, err, httperr.Mapping{Target: domain.ErrProtectedEnvironmentConfirmation,
			Status: http.StatusConflict, Code: httperr.CodeProtectedEnvironment, Message: ""},
			httperr.Mapping{Target: service.ErrAccessProfileOwnerRequired,
				Status: http.StatusForbidden, Code: httperr.CodePermissionDenied, Message: "workspace owner permission is required"},
			httperr.Map(service.ErrSecretConfigurationOwnerRequired, http.StatusForbidden, service.ErrSecretConfigurationOwnerRequired.Error()),
			httperr.Map(service.ErrCredentialRotationUnsupported, http.StatusBadRequest, service.ErrCredentialRotationUnsupported.Error()),
			httperr.Map(errTooManyPolicyTests, http.StatusTooManyRequests, errTooManyPolicyTests.Error()),
			httperr.Map(service.ErrHostCheckInProgress, http.StatusConflict, service.ErrHostCheckInProgress.Error()),
			httperr.Map(service.ErrHostCheckUnavailable, http.StatusServiceUnavailable, service.ErrHostCheckUnavailable.Error()))
	}
	if status == http.StatusNoContent {
		return c.NoContent(status)
	}
	if other, ok := any(result).(withStatus); ok {
		return c.JSON(other.status, other.body)
	}
	return c.JSON(status, result)
}

// withStatus is a result that answers with another status than the route's.
type withStatus struct {
	status int
	body   any
}

func bind(c echo.Context, target any) func() error {
	return func() error { return jsonbody.Decode(c, target) }
}

func pathID(c echo.Context, id *resource.ID) func() error {
	return func() (err error) {
		*id, err = resource.ParseResourceID(c.Param("id"))
		return err
	}
}

func all(steps ...func() error) func() error {
	return func() error {
		for _, step := range steps {
			if err := step(); err != nil {
				return err
			}
		}
		return nil
	}
}

// @Summary List managed hosts
// @Description Keyset-paginated; filter by selector, one Host Group (narrowed by selector), environment ID and phase. Read the group before filtering by it: a server without group support ignores the parameter.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param selector query string false "Selector, for example tier=web"
// @Param group query string false "Host Group name or ID"
// @Param environment query int false "Environment ID"
// @Param phase query string false "Pending, Active or Deleting"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.Host]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts [get]
func (h *Handler) ListHosts(c echo.Context) error {
	query := service.HostQuery{Selector: c.QueryParam("selector"), Group: c.QueryParam("group"), Phase: resource.HostPhase(c.QueryParam("phase")),
		After: resource.ID(c.QueryParam("cursor"))}
	return call(c, http.StatusOK, all(queryInt(c, "environment", &query.EnvironmentID), queryInt(c, "limit", &query.Limit)),
		func(ctx context.Context, p domain.Principal) (*resource.Page[resource.Host], error) {
			return h.hosts.ListHosts(ctx, p, query)
		})
}

// @Summary Create a managed host
// @Description Binding an Access Profile needs the workspace owner.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body hostRequest true "Request"
// @Success 201 {object} resource.Host
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 422 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts [post]
func (h *Handler) CreateHost(c echo.Context) error {
	var request hostRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.Host, error) {
		return h.hosts.CreateHostInEnvironment(ctx, p, request.EnvironmentID, request.Name, request.Labels, request.Spec)
	})
}

// @Summary Register up to 100 managed hosts at once
// @Description Items are independent (partial success) and create-only: an existing name is reported as a conflict. With validateOnly nothing is written. Binding an Access Profile needs the workspace owner, per item. No commands run and no host keys are trusted.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body hostBatchRequest true "Request"
// @Success 200 {object} service.BatchHostsResult
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/batch [post]
func (h *Handler) CreateHostsBatch(c echo.Context) error {
	var request hostBatchRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.BatchHostsResult, error) {
		hosts := make([]service.HostCreate, len(request.Hosts))
		for i, host := range request.Hosts {
			hosts[i] = service.HostCreate{Name: host.Name, EnvironmentID: host.EnvironmentID, Labels: host.Labels, Spec: host.Spec}
		}
		return h.hosts.CreateHostsBatch(ctx, p, hosts, request.ValidateOnly)
	})
}

// @Summary Get a managed host
// @Description Includes the latest facts the host reported (system.facts), with their collection time; facts is null when none are stored.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostDetail
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id} [get]
func (h *Handler) GetHost(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostDetail, error) {
		return h.hosts.GetHostDetail(ctx, p, id)
	})
}

// @Summary Get a managed host's fact history
// @Description The facts as they changed, newest first, at most 100 entries. An entry is added only when something other than the collection time or the available bytes changed.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostFactsHistory
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/facts/history [get]
func (h *Handler) GetHostFactsHistory(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostFactsHistory, error) {
		return h.hosts.GetHostFactsHistory(ctx, p, id)
	})
}

// @Summary Get a managed host's package inventory
// @Description The latest packages an agent host reported (system.packages), with their collection time and package manager. truncated says that at least one installed package was left out. inventory is null when none is stored.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostPackages
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/packages [get]
func (h *Handler) GetHostPackages(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostPackages, error) {
		return h.hosts.GetHostPackages(ctx, p, id)
	})
}

// @Summary Replace a managed host spec
// @Description Changing the profile, endpoint or trust of a bound host needs the owner.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Param request body hostUpdateRequest true "Request"
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 422 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id} [put]
func (h *Handler) UpdateHost(c echo.Context) error {
	var id resource.ID
	var request hostUpdateRequest
	return call(c, http.StatusNoContent, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (any, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		return nil, h.hosts.UpdateHostInEnvironment(ctx, p, id, request.Revision, request.Generation, request.EnvironmentID, request.Spec)
	})
}

// @Summary Delete a managed host
// @Description Refused with 409 while an operation targets the host.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Param revision query int true "Current revision"
// @Param confirmEnvironment query []string false "Name of the host's environment, needed when it is protected (409 without it)" collectionFormat(multi)
// @Success 204
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id} [delete]
func (h *Handler) DeleteHost(c echo.Context) error {
	var id resource.ID
	var revision int
	return call(c, http.StatusNoContent, all(pathID(c, &id), queryInt(c, "revision", &revision)), func(ctx context.Context, p domain.Principal) (any, error) {
		if revision <= 0 {
			return nil, domain.ErrInvalidInput
		}
		ctx = domain.WithConfirmedEnvironments(ctx, c.QueryParams()["confirmEnvironment"])
		return nil, h.hosts.DeleteHost(ctx, p, id, uint64(revision))
	})
}

// @Summary Replace a host's labels
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Param request body labelsRequest true "Request"
// @Success 200 {object} resource.Host
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/labels [patch]
func (h *Handler) SetHostLabels(c echo.Context) error {
	var id resource.ID
	var request labelsRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Host, error) {
		return h.hosts.SetHostLabels(ctx, p, id, request.Revision, request.Labels)
	})
}

// @Summary Trust a host's SSH host keys
// @Description Workspace owner only. Name the exact fingerprints you reviewed (usually status.observedHostKeys) and the
// @Description spec generation you saw. A Host that already trusts keys needs replace=true, so a changed key is never
// @Description accepted by accident. The Host is then verified again with the trusted keys.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Param request body trustRequest true "Reviewed fingerprints"
// @Success 200 {object} resource.Host
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/hosts/{id}/trust [post]
func (h *Handler) TrustHostKeys(c echo.Context) error {
	var id resource.ID
	var request trustRequest
	return call(c, http.StatusOK, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.Host, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		return h.hosts.TrustHostKeys(ctx, p, id, request.Generation, request.Fingerprints, request.Replace)
	})
}

// @Summary Check a Host's SSH access now
// @Description Workspace operator or owner. Verifies the Host the way the controller does (address policy, pinned host key,
// @Description authentication) and answers with the Ready reason. It sends no command, trusts no key and changes nothing;
// @Description a changed or unknown key fails closed (HostKeyChanged, HostKeyPendingApproval, HostKeyNotTrusted).
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Host ID"
// @Success 200 {object} service.HostCheck
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/managed/hosts/{id}/check [post]
func (h *Handler) CheckHost(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.HostCheck, error) {
		return h.hosts.CheckHost(ctx, p, id)
	})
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

// @Summary List operations
// @Description Newest first; summaries never contain argv or output.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param state query []string false "Operation state; repeat it for runs in any of several" collectionFormat(multi)
// @Param host query string false "Host ID"
// @Param retryOf query string false "Only the runs that retry this run ID"
// @Param createdAfter query string false "RFC 3339 time"
// @Param createdBefore query string false "RFC 3339 time"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.OperationSummary]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations [get]
func (h *Handler) ListOperations(c echo.Context) error {
	filter := resource.OperationListFilter{HostID: resource.ID(c.QueryParam("host")),
		RetryOf: resource.ID(c.QueryParam("retryOf")), After: c.QueryParam("cursor")}
	parse := all(queryInt(c, "limit", &filter.Limit), queryStates(c, &filter.States), queryTime(c, "createdAfter", &filter.CreatedAfter),
		queryTime(c, "createdBefore", &filter.CreatedBefore))
	return call(c, http.StatusOK, parse, func(ctx context.Context, p domain.Principal) (*resource.Page[resource.OperationSummary], error) {
		return h.operations.ListOperations(ctx, p, filter)
	})
}

// @Summary Submit an operation
// @Description Target hostIds, or a rule; expectTargetsHash binds the run to a preview (409 targets_changed).
// @Description Give task (a task name with its input: argv over SSH for hosts with an ssh Access Profile, or an agent
// @Description capability such as runtime.info or service.status for hosts with an agent Access Profile) or template, not both.
// @Description Results arrive per target.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body operationRequest true "Request"
// @Param Idempotency-Key header string false "1-128 of A-Z a-z 0-9 . _ : -. Repeating it returns the first Operation (409 idempotency_key_reused for a different request). Require idempotencyKey in the reply: older servers ignore the header."
// @Success 202 {object} resource.Operation
// @Header 202 {string} Location "The Operation to poll"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations [post]
func (h *Handler) SubmitOperation(c echo.Context) error {
	var request operationRequest
	return call(c, http.StatusAccepted, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		// Permission first: a reader learns nothing about the request's shape.
		if !p.AllowsSomewhere(domain.PermissionRunsExecute) {
			return nil, domain.ErrPermissionDenied
		}
		keys := c.Request().Header.Values(idempotencyHeader)
		task := service.TaskRequest{Task: request.Task, Concurrency: request.Concurrency, Retry: request.Retry, RetryOf: request.RetryOf, Reason: request.Reason}
		submit := func(ctx context.Context) (*resource.Operation, error) {
			if request.Template != nil {
				return h.operations.SubmitFromTemplate(ctx, p, service.TemplateRunRequest{Template: *request.Template,
					HostIDs: request.HostIDs, Targets: request.Targets, ExpectTargetsHash: request.ExpectTargetsHash,
					Concurrency: request.Concurrency, Retry: request.Retry, RetryOf: request.RetryOf, Reason: request.Reason})
			}
			if request.Targets != nil {
				return h.operations.SubmitOperationForRule(ctx, p, *request.Targets, request.ExpectTargetsHash, task)
			}
			return h.operations.SubmitOperation(ctx, p, request.HostIDs, task)
		}
		switch {
		case request.Template != nil && (request.Task.Name != "" || len(request.Task.Input) > 0 || request.Task.TimeoutSeconds != 0):
			return nil, domainInput("give either task or template, not both")
		case request.Template == nil && request.Task.Name == "":
			return nil, domainInput("give a task")
		case request.Targets != nil && len(request.HostIDs) > 0:
			return nil, domainInput("give either hostIds or targets, not both")
		// A template's default target may be previewed and held to its hash.
		case request.Template == nil && request.Targets == nil && request.ExpectTargetsHash != "":
			return nil, domainInput("expectTargetsHash requires targets")
		case len(keys) > 1:
			return nil, domainInput("send one Idempotency-Key")
		case len(keys) == 1:
			operation, err := h.operations.SubmitIdempotent(ctx, p, keys[0], service.SubmitRequest{HostIDs: request.HostIDs, Targets: request.Targets, Template: request.Template, TaskRequest: task}, submit)
			return locate(c, operation, err)
		default:
			operation, err := submit(ctx)
			return locate(c, operation, err)
		}
	})
}

// @Summary Preview the hosts a target rule selects
// @Description targets.groups (Host Group names or IDs) selects the union of the groups' members, narrowed by selector; it cannot be combined with all. The response echoes the applied groups: a client that sends groups must require the echo and submit with expectTargetsHash.
// @Tags Managed
// @Produce json
// @Accept json
// @Security BearerAuth
// @Param request body previewRequest true "Request"
// @Success 200 {object} resource.HostTargetSet
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/preview [post]
func (h *Handler) PreviewOperation(c echo.Context) error {
	var request previewRequest
	return call(c, http.StatusOK, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.HostTargetSet, error) {
		return h.hosts.PreviewTargets(ctx, p, request.Targets)
	})
}

// @Summary Get an operation
// @Description Readers see no task input or output.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} resource.Operation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id} [get]
func (h *Handler) GetOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		return h.operations.GetOperation(ctx, p, id)
	})
}

// @Summary Export a finished operation
// @Description The finished Operation with each target's stored output (stdout, stderr, exit code, whether output expired) as one JSON document. Only callers allowed to execute runs may export; each export is audited (operation.exported). A run that has not finished answers 409.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} resource.OperationExport
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/export [get]
func (h *Handler) ExportOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.OperationExport, error) {
		return h.operations.ExportOperation(ctx, p, id)
	})
}

// @Summary Get one target's output
// @Description One stream of one target's output: live while a detached command runs (poll it to follow), final afterwards. Long output keeps its first and last 15 KiB; bytes is the full size. Only callers allowed to execute runs may read output.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Param hostId path string true "Target Host ID"
// @Param stream query string false "stdout (default) or stderr"
// @Param from query int false "Stream byte offset to start from (the previous response's next)"
// @Success 200 {object} resource.TargetOutput
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/targets/{hostId}/output [get]
func (h *Handler) TargetOutput(c echo.Context) error {
	var id, hostID resource.ID
	stream := resource.OutputStream(c.QueryParam("stream"))
	if stream == "" {
		stream = resource.StreamStdout
	}
	var from int64
	parse := all(pathID(c, &id), func() (err error) {
		hostID, err = resource.ParseResourceID(c.Param("hostId"))
		return err
	}, func() (err error) {
		if raw := c.QueryParam("from"); raw != "" {
			from, err = strconv.ParseInt(raw, 10, 64)
		}
		return err
	})
	return call(c, http.StatusOK, parse, func(ctx context.Context, p domain.Principal) (*resource.TargetOutput, error) {
		return h.operations.TargetOutput(ctx, p, id, hostID, stream, from)
	})
}

// @Summary Approve a run that waits for approval
// @Description Owner-only. The owner who started the run cannot approve it. The run is queued and executes as submitted. 409 when the run is not waiting or its window closed (it is then cancelled).
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} resource.Operation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/approve [post]
func (h *Handler) ApproveOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		return h.operations.ApproveOperation(ctx, p, id)
	})
}

// @Summary Reject a run that waits for approval
// @Description Owner-only. The owner who started the run cannot decide it. The run is cancelled and nothing runs.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 200 {object} resource.Operation
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/reject [post]
func (h *Handler) RejectOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		return h.operations.RejectOperation(ctx, p, id)
	})
}

// locate sets the Location of an accepted Operation, which the caller polls
// (ADR-033), and passes the result on.
func locate(c echo.Context, operation *resource.Operation, err error) (*resource.Operation, error) {
	if err == nil && operation != nil {
		c.Response().Header().Set(echo.HeaderLocation, "/api/v1/managed/operations/"+string(operation.ID))
	}
	return operation, err
}

// @Summary Request cancellation of an operation
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Operation ID"
// @Success 202 {object} resource.Operation
// @Header 202 {string} Location "The Operation to poll"
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/operations/{id}/cancel [post]
func (h *Handler) CancelOperation(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusAccepted, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*resource.Operation, error) {
		operation, err := h.operations.CancelOperation(ctx, p, id)
		return locate(c, operation, err)
	})
}

type inputError string

func (e inputError) Error() string        { return string(e) }
func (e inputError) Is(target error) bool { return target == domain.ErrInvalidInput }

func domainInput(message string) error { return inputError(message) }
