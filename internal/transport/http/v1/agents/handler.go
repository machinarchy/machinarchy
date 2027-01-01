// Package agents serves /api/v1/agents: enrolled host agents and synchronous
// capability calls through the agent gateway.
package agents

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/transport/http/agentinstall"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
	"github.com/machinarchy/machinarchy/internal/transport/http/listpage"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// Lister reads enrolled agents and manages enrolment tokens (the store,
// available in every process).
type Lister interface {
	ListAgents(ctx context.Context, cursor string, limit int) ([]resource.Agent, string, error)
	resource.EnrollmentTokenStore
}

// Gateway revokes agents; it is nil in processes that
// do not run the gateway (the standalone API).
type Gateway interface {
	Revoke(ctx context.Context, agentID string) error
}

// SigningKeys manages the controller signing keys (agentkeys.Manager); nil
// when the gateway is not configured.
type SigningKeys interface {
	// PublicKeys are the keys agents must pin: active, then next.
	PublicKeys() []string
	List(ctx context.Context) ([]resource.SigningKey, error)
	Stage(ctx context.Context, actor domain.Principal) (resource.SigningKey, error)
	Activate(ctx context.Context, actor domain.Principal) (resource.SigningKey, error)
	Discard(ctx context.Context, actor domain.Principal) (resource.SigningKey, error)
}

type Handler struct {
	lister   Lister
	gateway  Gateway
	keys     SigningKeys
	join     JoinTokens
	agentURL string
	// release is the agent release the server carries; "" when it carries none.
	release string
	// installer hands out the agent; nil when this server does not.
	installer *agentinstall.Installer
}

// WithInstaller names the server's own installer to those who add a host.
func (h *Handler) WithInstaller(installer *agentinstall.Installer) *Handler {
	h.installer = installer
	return h
}

// WithAgentRelease names the agent release the server carries, so the list can
// say which agents are behind it. Nobody outside is asked.
func (h *Handler) WithAgentRelease(version string) *Handler {
	h.release = version
	return h
}

// WithJoinTokens adds the join token routes.
func (h *Handler) WithJoinTokens(join JoinTokens) *Handler {
	h.join = join
	return h
}

// WithAgentURL adds the address agents connect to to the answers that tell how
// to enrol one (ADR-135 §2); empty when the server knows none.
func (h *Handler) WithAgentURL(url string) *Handler {
	h.agentURL = url
	return h
}

// NewHandler creates the handler. keys is nil when the gateway is not
// configured.
func NewHandler(lister Lister, gateway Gateway, keys SigningKeys) *Handler {
	return &Handler{lister: lister, gateway: gateway, keys: keys}
}

type createTokenRequest struct {
	// Hostname, when set, is the only hostname this token enrols.
	Hostname string `json:"hostname,omitempty"`
	// TTLSeconds defaults to 3600; 60 to 86400.
	TTLSeconds int `json:"ttlSeconds,omitempty"`
	// HostID binds the agent that enrols with this token to this managed
	// host (its Access Profile uses the agent connector), replacing any
	// earlier binding of the host (ADR-057).
	HostID string `json:"hostId,omitempty"`
}

// tokenView is an enrolment token as the API shows it: never the secret or
// its hash.
type tokenView struct {
	ID          string     `json:"id"`
	Hostname    string     `json:"hostname,omitempty"`
	HostID      string     `json:"hostId,omitempty"`
	CreatedBy   int        `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	ExpiresAt   time.Time  `json:"expiresAt"`
	UsedAt      *time.Time `json:"usedAt,omitempty"`
	UsedByAgent string     `json:"usedByAgent,omitempty"`
	RevokedAt   *time.Time `json:"revokedAt,omitempty"`
}

func viewToken(token resource.EnrollmentToken) tokenView {
	return tokenView{ID: token.ID, Hostname: token.Hostname, HostID: token.HostID, CreatedBy: token.CreatedBy, CreatedAt: token.CreatedAt,
		ExpiresAt: token.ExpiresAt, UsedAt: token.UsedAt, UsedByAgent: token.UsedByAgent, RevokedAt: token.RevokedAt}
}

type createTokenResponse struct {
	tokenView
	// Token is the secret, shown only in this response.
	Token string `json:"token"`
	// AgentURL is the address agents connect to, when the server knows one.
	AgentURL string `json:"agentUrl,omitempty"`
}

type tokenList struct {
	Items      []tokenView `json:"items"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

// createToken godoc
// @Summary Issue a single-use agent enrolment token
// @Description Owner only. The secret is returned once and stored only as a hash. It enrols one agent before it expires
// @Description (default 1 hour), optionally only from the given hostname. Configure it on the host as
// @Description MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE.
// @Tags Agents
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body createTokenRequest false "Optional hostname binding and lifetime"
// @Success 201 {object} createTokenResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/enrollment-tokens [post]
func (h *Handler) CreateToken(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	var request createTokenRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	if request.TTLSeconds < 0 {
		return httperr.BadRequest(c, "ttlSeconds must be positive")
	}
	secret, token, err := resource.NewEnrollmentToken(request.Hostname, time.Duration(request.TTLSeconds)*time.Second, principal.UserID, time.Now())
	if err != nil {
		return httperr.BadRequest(c, err.Error())
	}
	if request.HostID != "" {
		if resource.ID(request.HostID).Validate() != nil {
			return httperr.BadRequest(c, "hostId must be a managed host ID")
		}
		token.HostID = request.HostID
	}
	if err := h.lister.CreateEnrollmentToken(c.Request().Context(), token); err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusCreated, createTokenResponse{tokenView: viewToken(token), Token: secret, AgentURL: h.agentURL})
}

// listTokens godoc
// @Summary List agent enrolment tokens
// @Description Owner only. Newest first, a page at a time. Secrets are never returned. A token is deleted 90 days after it expired.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size (default 100, maximum 500)"
// @Success 200 {object} tokenList
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/enrollment-tokens [get]
func (h *Handler) ListTokens(c echo.Context) error {
	limit, err := listpage.Limit(c.QueryParam("limit"))
	if err != nil {
		return httperr.BadRequest(c, err.Error())
	}
	tokens, next, err := h.lister.ListEnrollmentTokens(c.Request().Context(), c.QueryParam("cursor"), limit)
	if err != nil {
		return respondError(c, err)
	}
	views := make([]tokenView, 0, len(tokens))
	for _, token := range tokens {
		views = append(views, viewToken(token))
	}
	return c.JSON(http.StatusOK, tokenList{Items: views, NextCursor: next})
}

// revokeToken godoc
// @Summary Revoke an unused agent enrolment token
// @Description Owner only. Needs the ID, not the secret, so it also ends a token whose secret was lost.
// @Tags Agents
// @Security BearerAuth
// @Param id path string true "Token ID"
// @Success 204
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/enrollment-tokens/{id} [delete]
func (h *Handler) RevokeToken(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	if err := h.lister.RevokeEnrollmentToken(c.Request().Context(), c.Param("id"), principal.UserID, time.Now().UTC()); err != nil {
		if errors.Is(err, resource.ErrEnrollmentTokenNotFound) {
			return httperr.Status(c, http.StatusNotFound, "no unused enrolment token with this ID")
		}
		return respondError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// agentView is an enrolled agent as listed. It names its fields (like
// tokenView) so key material and lease ids can never be added by accident.
type agentView struct {
	ID           string `json:"id"`
	Hostname     string `json:"hostname"`
	AgentVersion string `json:"agentVersion"`
	// AvailableVersion is the newer agent release the server carries, without
	// a "v"; missing when the agent is not behind it or is revoked.
	AvailableVersion string `json:"availableVersion,omitempty"`
	OS               string `json:"os"`
	Architecture     string `json:"architecture"`
	// HostID is the managed host the agent is bound to.
	HostID         string     `json:"hostId,omitempty"`
	Capabilities   []string   `json:"capabilities"`
	LeaseExpiresAt time.Time  `json:"leaseExpiresAt"`
	RegisteredAt   time.Time  `json:"registeredAt"`
	LastSeenAt     time.Time  `json:"lastSeenAt"`
	RevokedAt      *time.Time `json:"revokedAt,omitempty"`
	// Connected is true while the agent holds an unexpired, unrevoked lease.
	Connected bool `json:"connected"`
	// ClientCertificate is true when the last registration or lease renewal
	// presented the agent's TLS client certificate.
	ClientCertificate bool `json:"clientCertificate"`
	// Unused is true for an identity that is not revoked and has no host
	// (ADR-134 §5), apart from development agents of the shared token.
	Unused bool `json:"unused"`
	// SharedSince is set while two machines use this identity (ADR-134);
	// Address is where the last lease renewal came from, OtherAddress where
	// the other machine's did.
	SharedSince  *time.Time `json:"sharedSince,omitempty"`
	Address      string     `json:"address,omitempty"`
	OtherAddress string     `json:"otherAddress,omitempty"`
	// CanSettle is true once one machine of a shared identity has renewed alone
	// for ten minutes; until then Address is only the last of two.
	CanSettle bool `json:"canSettle,omitempty"`
}

// agentList is the response of GET /api/v1/agents.
type agentList struct {
	Items      []agentView `json:"items"`
	NextCursor string      `json:"nextCursor,omitempty"`
}

// list godoc
// @Summary List enrolled agents
// @Description Oldest first, a page at a time, revoked agents too.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size (default 100, maximum 500)"
// @Success 200 {object} agentList
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents [get]
func (h *Handler) List(c echo.Context) error {
	limit, err := listpage.Limit(c.QueryParam("limit"))
	if err != nil {
		return httperr.BadRequest(c, err.Error())
	}
	agents, next, err := h.lister.ListAgents(c.Request().Context(), c.QueryParam("cursor"), limit)
	if err != nil {
		return httperr.FromError(c, err)
	}
	now := time.Now()
	items := make([]agentView, len(agents))
	for i, agent := range agents {
		items[i] = agentView{ID: agent.ID, Hostname: agent.Hostname, AgentVersion: agent.AgentVersion, OS: agent.OS,
			Architecture: agent.Architecture, HostID: agent.BoundHostID, Capabilities: agent.Capabilities, LeaseExpiresAt: agent.LeaseExpiresAt,
			RegisteredAt: agent.RegisteredAt, LastSeenAt: agent.LastSeenAt, RevokedAt: agent.RevokedAt, Connected: agent.Connected(now),
			ClientCertificate: agent.ClientCert,
			Unused:            agent.RevokedAt == nil && agent.BoundHostID == "" && !agent.SharedEnrollment}
		if agent.RevokedAt == nil && newerRelease(h.release, agent.AgentVersion) {
			items[i].AvailableVersion = h.release
		}
		// Addresses are told only when there is something to settle.
		if agent.SharedSince != nil {
			items[i].SharedSince, items[i].Address, items[i].OtherAddress = agent.SharedSince, agent.Address, agent.OtherAddress
			items[i].CanSettle = agent.CanSettle(now)
		}
	}
	return c.JSON(http.StatusOK, agentList{Items: items, NextCursor: next})
}

// controllerKey godoc
// @Summary Get the controller public key agents must trust
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Success 200 {object} controllerKeyResponse
// @Failure 401 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/controller-key [get]
func (h *Handler) ControllerKey(c echo.Context) error {
	var keys []string
	if h.keys != nil {
		keys = h.keys.PublicKeys()
	}
	if len(keys) == 0 {
		return httperr.Status(c, http.StatusServiceUnavailable, "the agent gateway is not configured")
	}
	response := controllerKeyResponse{PublicKey: keys[0], PublicKeys: keys, AgentURL: h.agentURL}
	if len(keys) > 1 {
		response.NextPublicKey = keys[1]
	}
	if h.installer != nil {
		if offer, ok := h.installer.Offer(c.Request()); ok {
			response.InstallURL, response.InstallSHA256 = offer.URL, offer.SHA256
		}
	}
	return c.JSON(http.StatusOK, response)
}

// controllerKeyResponse lists the keys agents must pin. During a signing-key
// rotation it holds two: pin both (comma-separated) before the controller
// switches.
type controllerKeyResponse struct {
	// PublicKey signs today.
	PublicKey string `json:"publicKey"`
	// NextPublicKey is announced for a rotation; empty otherwise.
	NextPublicKey string `json:"nextPublicKey,omitempty"`
	// PublicKeys is the value for MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY.
	PublicKeys []string `json:"publicKeys"`
	// AgentURL is the address agents connect to, when the server knows one.
	AgentURL string `json:"agentUrl,omitempty"`
	// InstallURL is the installer that this server hands out, for a machine
	// that is to join (ADR-137), and InstallSHA256 its checksum, for one that
	// does not know the server's certificate. Both are missing when agents are
	// off or the server carries no release of the agent.
	InstallURL    string `json:"installUrl,omitempty"`
	InstallSHA256 string `json:"installSha256,omitempty"`
}

// revoke godoc
// @Summary Revoke an agent
// @Tags Agents
// @Security BearerAuth
// @Param id path string true "Agent ID"
// @Success 204
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/{id}/revoke [post]
func (h *Handler) Revoke(c echo.Context) error {
	if h.gateway == nil {
		return httperr.Status(c, http.StatusServiceUnavailable, "this process does not run the agent gateway")
	}
	if err := h.gateway.Revoke(c.Request().Context(), c.Param("id")); err != nil {
		return respondError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

var errorMappings = []httperr.Mapping{
	httperr.Map(resource.ErrAgentNotFound, http.StatusNotFound, "agent not found"),
	// 400 for everything wrong in a request (ADR-126).
	httperr.Map(domain.ErrEnvironmentUnknown, http.StatusBadRequest, ""),
	{Target: domain.ErrProtectedEnvironmentConfirmation, Status: http.StatusConflict, Code: httperr.CodeProtectedEnvironment},
	httperr.Map(resource.ErrJoinRejected, http.StatusUnauthorized, ""),
	// The start script tries again after a 409, and stops after a 403.
	httperr.Map(resource.ErrJoinAddressHeld, http.StatusForbidden, ""),
	httperr.Map(resource.ErrJoinEntryUnusable, http.StatusForbidden, ""),
	httperr.Map(resource.ErrJoinAddressTaken, http.StatusConflict, ""),
	httperr.Map(resource.ErrJoinTokenNotFound, http.StatusNotFound, "no join token with this ID that is not revoked"),
	httperr.Map(resource.ErrBrokerUnavailable, http.StatusServiceUnavailable, ""),
	httperr.Map(context.DeadlineExceeded, http.StatusGatewayTimeout, "the agent did not answer in time"),
}

// respondError writes err as an API error and logs unexpected ones.
func respondError(c echo.Context, err error) error {
	return httperr.FromError(c, err, errorMappings...)
}

// signingKeyView is a signing key as the API shows it: public data only,
// never the secret reference or key material.
type signingKeyView struct {
	ID          string     `json:"id"`
	State       string     `json:"state" enums:"next,active,retired"`
	PublicKey   string     `json:"publicKey"`
	Origin      string     `json:"origin" enums:"generated,imported"`
	CreatedBy   int        `json:"createdBy,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
	ActivatedAt *time.Time `json:"activatedAt,omitempty"`
	RetiredAt   *time.Time `json:"retiredAt,omitempty"`
}

func viewSigningKey(key resource.SigningKey) signingKeyView {
	return signingKeyView{ID: key.ID, State: string(key.State), PublicKey: agentv1.EncodePublicKey(key.PublicKey),
		Origin: string(key.Origin), CreatedBy: key.CreatedBy, CreatedAt: key.CreatedAt, ActivatedAt: key.ActivatedAt, RetiredAt: key.RetiredAt}
}

// SigningKeysResponse lists the controller signing keys.
type SigningKeysResponse struct {
	Items []signingKeyView `json:"items"`
}

func (h *Handler) signingKeyAction(c echo.Context, act func(context.Context, domain.Principal) (resource.SigningKey, error), status int) error {
	if h.keys == nil {
		return httperr.Status(c, http.StatusServiceUnavailable, "the agent gateway is not configured")
	}
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	key, err := act(c.Request().Context(), principal)
	switch {
	case errors.Is(err, resource.ErrSigningKeyStaged):
		return httperr.Status(c, http.StatusConflict, "a next signing key is already staged; activate or discard it first")
	case errors.Is(err, resource.ErrNoStagedSigningKey):
		return httperr.Status(c, http.StatusConflict, "no next signing key is staged")
	case err != nil:
		return respondError(c, err)
	}
	return c.JSON(status, viewSigningKey(key))
}

// listSigningKeys godoc
// @Summary List the controller signing keys (owner)
// @Description Active signs everything sent to agents; next is announced for a rotation; retired keys are kept for the record. Private keys are never returned.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Success 200 {object} SigningKeysResponse
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/signing-keys [get]
func (h *Handler) ListSigningKeys(c echo.Context) error {
	if h.keys == nil {
		return httperr.Status(c, http.StatusServiceUnavailable, "the agent gateway is not configured")
	}
	keys, err := h.keys.List(c.Request().Context())
	if err != nil {
		return respondError(c, err)
	}
	items := make([]signingKeyView, len(keys))
	for i, key := range keys {
		items[i] = viewSigningKey(key)
	}
	return c.JSON(http.StatusOK, SigningKeysResponse{Items: items})
}

// stageSigningKey godoc
// @Summary Stage the next controller signing key (owner)
// @Description Generates a key and announces it at /controller-key. Pin both keys on every agent before activating it.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Success 201 {object} signingKeyView
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/signing-keys/next [post]
func (h *Handler) StageSigningKey(c echo.Context) error {
	return h.signingKeyAction(c, func(ctx context.Context, p domain.Principal) (resource.SigningKey, error) {
		return h.keys.Stage(ctx, p)
	}, http.StatusCreated)
}

// activateSigningKey godoc
// @Summary Activate the next controller signing key (owner)
// @Description The next key starts signing; the active key retires. Agents that do not pin the next key reject every message after this.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Success 200 {object} signingKeyView
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/signing-keys/next/activate [post]
func (h *Handler) ActivateSigningKey(c echo.Context) error {
	return h.signingKeyAction(c, func(ctx context.Context, p domain.Principal) (resource.SigningKey, error) {
		return h.keys.Activate(ctx, p)
	}, http.StatusOK)
}

// discardSigningKey godoc
// @Summary Discard the next controller signing key (owner)
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Success 200 {object} signingKeyView
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 503 {object} httperr.Body
// @Router /api/v1/agents/signing-keys/next [delete]
func (h *Handler) DiscardSigningKey(c echo.Context) error {
	return h.signingKeyAction(c, func(ctx context.Context, p domain.Principal) (resource.SigningKey, error) {
		return h.keys.Discard(ctx, p)
	}, http.StatusOK)
}

// releaseNumber reads "1.2.3" or "v1.2.3". Anything else, such as a
// development build, is not a release.
func releaseNumber(version string) (number [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(version, "v"), ".")
	if len(parts) != len(number) {
		return number, false
	}
	for i, part := range parts {
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return number, false
		}
		number[i] = n
	}
	return number, true
}

// newerRelease reports whether carried is a later release than reported.
func newerRelease(carried, reported string) bool {
	have, haveOK := releaseNumber(reported)
	want, wantOK := releaseNumber(carried)
	return haveOK && wantOK && slices.Compare(want[:], have[:]) > 0
}
