package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

const joinTokensPath = "/api/v1/agents/join-tokens" //nolint:gosec // G101: a route, not a credential

// JoinTokenClient manages join tokens: with one, a new server adds itself as a
// host (ADR-129).
type JoinTokenClient interface {
	CreateJoinToken(ctx context.Context, input JoinTokenInput) (*IssuedJoinToken, error)
	ListJoinTokens(ctx context.Context) ([]JoinToken, error)
	RevokeJoinToken(ctx context.Context, id string) error
}

var _ JoinTokenClient = (*HTTPClient)(nil)

// JoinTokenInput creates a join token.
type JoinTokenInput struct {
	Name            string            `json:"name"`
	EnvironmentID   int               `json:"environmentId,omitempty"`
	Labels          map[string]string `json:"labels,omitempty"`
	AccessProfileID string            `json:"accessProfileId"`
	MaxHosts        int               `json:"maxHosts"`
	TTLSeconds      int64             `json:"ttlSeconds,omitempty"`
	// ForgetAfterSeconds removes a host that has not answered for so long.
	ForgetAfterSeconds int64 `json:"forgetAfterSeconds,omitempty"`
	// ConfirmEnvironment names the environment when it is protected.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// JoinToken describes a join token; its secret is never read again.
type JoinToken struct {
	ID              string            `json:"id" yaml:"id"`
	Name            string            `json:"name" yaml:"name"`
	EnvironmentID   int               `json:"environmentId" yaml:"environmentId"`
	Labels          map[string]string `json:"labels" yaml:"labels"`
	AccessProfileID string            `json:"accessProfileId" yaml:"accessProfileId"`
	// ConnectorKind is the way in, "ssh" or "agent"; "" from a server that
	// knows only SSH.
	ConnectorKind string `json:"connectorKind,omitempty" yaml:"connectorKind,omitempty"`
	MaxHosts      int    `json:"maxHosts" yaml:"maxHosts"`
	// Hosts is how many servers that came in with it are still hosts.
	Hosts     int        `json:"hosts" yaml:"hosts"`
	CreatedAt time.Time  `json:"createdAt" yaml:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt" yaml:"expiresAt"`
	RevokedAt *time.Time `json:"revokedAt,omitempty" yaml:"revokedAt,omitempty"`
	Refused   int        `json:"refused" yaml:"refused"`
	// ForgetAfterSeconds is 0 when every host is kept.
	ForgetAfterSeconds int64      `json:"forgetAfterSeconds,omitempty" yaml:"forgetAfterSeconds,omitempty"`
	LastRefusedAt      *time.Time `json:"lastRefusedAt,omitempty" yaml:"lastRefusedAt,omitempty"`
	// Warnings are "ends-soon", "full" and "refused".
	Warnings []string `json:"warnings,omitempty" yaml:"warnings,omitempty"`
}

// JoinReach is an assignment or a schedule that will act on a server that
// joins with the token.
type JoinReach struct {
	Kind       string `json:"kind" yaml:"kind"`
	Name       string `json:"name" yaml:"name"`
	Hosts      int    `json:"hosts" yaml:"hosts"`
	MaxTargets int    `json:"maxTargets" yaml:"maxTargets"`
}

// IssuedJoinToken is a new token with its secret, shown once, and what the
// start script needs.
type IssuedJoinToken struct {
	JoinToken `yaml:",inline"`
	Token     string      `json:"token" yaml:"token"`
	Username  string      `json:"username" yaml:"username"`
	PublicKey string      `json:"publicKey" yaml:"publicKey"`
	Reaches   []JoinReach `json:"reaches" yaml:"reaches"`
}

func (c *HTTPClient) CreateJoinToken(ctx context.Context, input JoinTokenInput) (*IssuedJoinToken, error) {
	var issued IssuedJoinToken
	if err := c.request(ctx, http.MethodPost, joinTokensPath, input, &issued); err != nil {
		return nil, err
	}

	return &issued, nil
}

func (c *HTTPClient) ListJoinTokens(ctx context.Context) ([]JoinToken, error) {
	return everyPage(bodyPages[JoinToken](ctx, c, joinTokensPath))
}

func (c *HTTPClient) RevokeJoinToken(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, joinTokensPath+"/"+url.PathEscape(id), nil, nil)
}
