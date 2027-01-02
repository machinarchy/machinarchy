package agents

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
	"github.com/machinarchy/machinarchy/internal/transport/http/listpage"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"
)

// JoinTokens holds the use cases of join tokens (the managed resource service).
type JoinTokens interface {
	CreateJoinToken(ctx context.Context, principal domain.Principal, spec resource.JoinTokenSpec) (*service.JoinTokenCreated, error)
	ListJoinTokens(ctx context.Context, principal domain.Principal, cursor string, limit int) ([]resource.JoinToken, string, error)
	RevokeJoinToken(ctx context.Context, principal domain.Principal, id string) error
	Join(ctx context.Context, request service.JoinRequest) (*service.Joined, error)
}

type createJoinTokenRequest struct {
	Name string `json:"name" validate:"required"`
	// EnvironmentID is where the servers land; 0 is the default environment.
	EnvironmentID   int               `json:"environmentId,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	AccessProfileID string            `json:"accessProfileId" validate:"required"`
	// MaxHosts is how many of its hosts may exist at once, 1 to 200.
	MaxHosts int `json:"maxHosts" validate:"required"`
	// TTLSeconds is how long servers get in; 0 means 24 hours, at most 90 days.
	TTLSeconds int64 `json:"ttlSeconds,omitempty"`
	// ForgetAfterSeconds removes a host that came in with the token and has
	// not answered for so long, 1 hour to 90 days; 0 keeps every host.
	ForgetAfterSeconds int64 `json:"forgetAfterSeconds,omitempty"`
	// ConfirmEnvironment names the environment when it is protected.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
}

type joinTokenView struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	EnvironmentID   int               `json:"environmentId"`
	Labels          map[string]string `json:"labels"`
	AccessProfileID string            `json:"accessProfileId"`
	// ConnectorKind is the way in: ssh for the start script and the join
	// route, agent for the enrolment of an agent. It is fixed with the token.
	ConnectorKind string `json:"connectorKind"`
	MaxHosts      int    `json:"maxHosts"`
	// Hosts counts those that came in with the token and still exist.
	Hosts     int        `json:"hosts"`
	CreatedBy int        `json:"createdBy"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty"`
	// ForgetAfterSeconds is 0 when every host is kept.
	ForgetAfterSeconds int64 `json:"forgetAfterSeconds,omitempty"`
	// Refused counts the joins the token refused.
	Refused       int        `json:"refused"`
	LastRefusedAt *time.Time `json:"lastRefusedAt,omitempty"`
	// Warnings is what needs a look: ends-soon, full, refused.
	Warnings []string `json:"warnings,omitempty"`
}

func viewJoinToken(t resource.JoinToken) joinTokenView {
	labels := t.Labels
	if labels == nil {
		labels = map[string]string{}
	}
	return joinTokenView{ID: t.ID, Name: t.Name, EnvironmentID: t.EnvironmentID, Labels: labels,
		AccessProfileID: string(t.AccessProfileID), ConnectorKind: string(t.Connector), MaxHosts: t.MaxHosts, Hosts: t.Hosts, CreatedBy: t.CreatedBy,
		CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt, RevokedAt: t.RevokedAt, Refused: t.Refused, LastRefusedAt: t.LastRefusedAt,
		Warnings: t.Warnings(time.Now()), ForgetAfterSeconds: int64(t.ForgetAfter / time.Second)}
}

type createJoinTokenResponse struct {
	joinTokenView
	// Token is the secret, shown only in this response.
	Token string `json:"token"`
	// Username and PublicKey are the login the server has to let in, empty for
	// an agent token.
	Username  string `json:"username"`
	PublicKey string `json:"publicKey"`
	// Reaches are the assignments and enabled schedules these servers will get.
	Reaches []joinReachView `json:"reaches"`
}

type joinReachView struct {
	// Kind is assignment or schedule.
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Hosts is how many it matches now; past MaxTargets it stops for all.
	Hosts      int `json:"hosts"`
	MaxTargets int `json:"maxTargets"`
}

type joinTokenList struct {
	Items      []joinTokenView `json:"items"`
	NextCursor string          `json:"nextCursor,omitempty"`
}

// createJoinToken godoc
// @Summary Make a join token for new servers
// @Description Owner in a login session only. Servers that join with it get its environment, tags and access entry, and at
// @Description most maxHosts of them exist at once. The entry is an SSH one whose public key the server knows, or one for
// @Description agents: an agent then sends the secret in place of its one-time enrolment token, and becomes a host. The
// @Description secret is returned once and stored only as a hash.
// @Tags Agents
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body createJoinTokenRequest true "Join token"
// @Success 201 {object} createJoinTokenResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/join-tokens [post]
func (h *Handler) CreateJoinToken(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	var request createJoinTokenRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	// Bounded first, so that the multiplication cannot wrap.
	if request.TTLSeconds < 0 || request.TTLSeconds > int64(resource.MaxJoinTokenTTL/time.Second) {
		return httperr.BadRequest(c, "ttlSeconds must be 60 to 90 days")
	}
	if request.ForgetAfterSeconds < 0 || request.ForgetAfterSeconds > int64(resource.MaxForgetAfter/time.Second) {
		return httperr.BadRequest(c, "forgetAfterSeconds must be 1 hour to 90 days")
	}
	ctx := c.Request().Context()
	if len(request.ConfirmEnvironment) > 0 {
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
	}
	created, err := h.join.CreateJoinToken(ctx, principal, resource.JoinTokenSpec{Name: request.Name,
		EnvironmentID: request.EnvironmentID, Labels: request.Labels, AccessProfileID: resource.ID(request.AccessProfileID),
		MaxHosts: request.MaxHosts, Lifetime: time.Duration(request.TTLSeconds) * time.Second,
		ForgetAfter: time.Duration(request.ForgetAfterSeconds) * time.Second})
	if err != nil {
		return respondError(c, err)
	}
	reaches := make([]joinReachView, 0, len(created.Reaches))
	for _, reach := range created.Reaches {
		reaches = append(reaches, joinReachView(reach))
	}
	return c.JSON(http.StatusCreated, createJoinTokenResponse{joinTokenView: viewJoinToken(created.JoinToken),
		Token: created.Token, Username: created.Username, PublicKey: created.PublicKey, Reaches: reaches})
}

// listJoinTokens godoc
// @Summary List join tokens
// @Description Owner in a login session only. Newest first, a page at a time, ended and revoked ones too. Secrets are never returned.
// @Tags Agents
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size (default 100, maximum 500)"
// @Success 200 {object} joinTokenList
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/join-tokens [get]
func (h *Handler) ListJoinTokens(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	limit, err := listpage.Limit(c.QueryParam("limit"))
	if err != nil {
		return httperr.BadRequest(c, err.Error())
	}
	tokens, next, err := h.join.ListJoinTokens(c.Request().Context(), principal, c.QueryParam("cursor"), limit)
	if err != nil {
		return respondError(c, err)
	}
	items := make([]joinTokenView, 0, len(tokens))
	for _, token := range tokens {
		items = append(items, viewJoinToken(token))
	}
	return c.JSON(http.StatusOK, joinTokenList{Items: items, NextCursor: next})
}

// revokeJoinToken godoc
// @Summary Revoke a join token
// @Description Owner in a login session only. No new server gets in with it; the hosts that are in stay.
// @Tags Agents
// @Security BearerAuth
// @Param id path string true "Token ID"
// @Success 204
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/agents/join-tokens/{id} [delete]
func (h *Handler) RevokeJoinToken(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok {
		return httperr.Unauthorized(c)
	}
	if err := h.join.RevokeJoinToken(c.Request().Context(), principal, c.Param("id")); err != nil {
		return respondError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

type joinRequest struct {
	Token string `json:"token" validate:"required"`
	// Name is what the server calls itself; a taken name gets a short ending.
	Name string `json:"name" validate:"required"`
	// HostKeys are the lines of /etc/ssh/ssh_host_*_key.pub, 1 to 8.
	HostKeys []string `json:"hostKeys" validate:"required"`
}

type joinResponse struct {
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	// UntrustedHostKeys are the fingerprints sent that the host, which was
	// there already, does not trust.
	UntrustedHostKeys []string `json:"untrustedHostKeys,omitempty"`
	// Note says what is left to do, when something is.
	Note string `json:"note,omitempty"`
}

// join godoc
// @Summary Add the calling server as a host
// @Description Needs no sign-in: the join token is the permission. The host gets the environment, tags and access entry of
// @Description the token, the address the request comes from (MACHINARCHY_TRUSTED_PROXIES applies) with SSH port 22, and
// @Description trusts the host keys sent. 201 for a new host, 200 when the same server is already there; its trusted keys stay, and
// @Description untrustedHostKeys lists what was sent beside them. A token that is
// @Description unknown, full, over, revoked or made for agents gets the same 401. Unknown tokens slow down the address they come from; a token
// @Description that would let the server in does not wait.
// @Tags Agents
// @Accept json
// @Produce json
// @Param request body joinRequest true "The server"
// @Success 201 {object} joinResponse
// @Success 200 {object} joinResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body "An owner has to act: trying again changes nothing"
// @Failure 409 {object} httperr.Body "Try again later"
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/join [post]
func (h *Handler) Join(c echo.Context) error {
	var request joinRequest
	if err := jsonbody.Decode(c, &request); err != nil {
		return jsonbody.Write(c, err, "invalid request body")
	}
	// The zero Addr of an address that does not parse is refused below.
	address, _ := netip.ParseAddr(c.RealIP()) //nolint:errcheck // see above
	joined, err := h.join.Join(c.Request().Context(), service.JoinRequest{Token: request.Token, Name: request.Name,
		HostKeys: request.HostKeys, Address: address})
	var limited *domain.ThrottledError
	if errors.As(err, &limited) {
		c.Response().Header().Set(echo.HeaderRetryAfter, strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
		return httperr.Status(c, http.StatusTooManyRequests, "too many join attempts from this network; retry after the time in Retry-After")
	}
	if err != nil {
		return respondError(c, err)
	}
	response := joinResponse{HostID: string(joined.HostID), Name: joined.Name, UntrustedHostKeys: joined.Untrusted}
	if len(joined.Untrusted) > 0 {
		response.Note = "host keys sent here are not trusted; an owner checks them with: machinarchy hosts trust " + joined.Name
	}
	if joined.Created {
		return c.JSON(http.StatusCreated, response)
	}
	return c.JSON(http.StatusOK, response)
}
