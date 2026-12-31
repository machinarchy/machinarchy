package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// InventoryClient is the rest of the inventory surface the env, access and
// host commands need (M3): environments, one Access Profile, agents and the
// controller key. Hosts, profile list/create and enrolment tokens live in
// Client and AccessClient; secret creation is ManagementClient.CreateSecret.
type InventoryClient interface {
	CreateEnvironment(ctx context.Context, environment Environment) (*Environment, error)
	// SetEnvironmentAccess chooses the access entry of new hosts; "" takes it away.
	SetEnvironmentAccess(ctx context.Context, environment Environment, accessID string) (*Environment, error)
	DeleteEnvironment(ctx context.Context, id int) error
	GetAccessProfile(ctx context.Context, id string) (*AccessProfileDetail, error)
	ListAgents(ctx context.Context) (json.RawMessage, error)
	RevokeAgent(ctx context.Context, id string) error
	// TrustAgentIdentity lets a Host whose agent identity two machines used go
	// on with the one that is left (ADR-134 §3).
	TrustAgentIdentity(ctx context.Context, hostID, agentID, address string, expectedRevision uint64) error
	ControllerKey(ctx context.Context) (*ControllerKey, error)
}

var _ InventoryClient = (*HTTPClient)(nil)

// AccessProfileDetail is one Access Profile with its current spec. The spec
// holds secret references only, never secret values.
type AccessProfileDetail struct {
	ID              string         `json:"id" yaml:"id"`
	Name            string         `json:"name" yaml:"name"`
	Description     string         `json:"description,omitempty" yaml:"description,omitempty"`
	CurrentRevision uint64         `json:"currentRevision" yaml:"currentRevision"`
	Spec            map[string]any `json:"spec,omitempty" yaml:"spec,omitempty"`
	// PublicKey and Fingerprint are set when the server generated the key (ADR-108).
	PublicKey   string    `json:"publicKey,omitempty" yaml:"publicKey,omitempty"`
	Fingerprint string    `json:"fingerprint,omitempty" yaml:"fingerprint,omitempty"`
	CreatedAt   time.Time `json:"createdAt" yaml:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt" yaml:"updatedAt"`
}

// ControllerKey is the public key(s) an agent must trust. PublicKeys is the
// value for the agent's MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY.
type ControllerKey struct {
	PublicKey     string   `json:"publicKey" yaml:"publicKey"`
	PublicKeys    []string `json:"publicKeys" yaml:"publicKeys"`
	NextPublicKey string   `json:"nextPublicKey,omitempty" yaml:"nextPublicKey,omitempty"`
	// InstallURL is where the server hands out the installer of the agent, and
	// InstallSHA256 the checksum of it. Empty when it hands out none.
	InstallURL    string `json:"installUrl,omitempty" yaml:"installUrl,omitempty"`
	InstallSHA256 string `json:"installSha256,omitempty" yaml:"installSha256,omitempty"`
}

// CreateEnvironment sends the name, the description, and the protection and the
// access entry when they are set.
func (c *HTTPClient) CreateEnvironment(ctx context.Context, environment Environment) (*Environment, error) {
	var created Environment
	body := map[string]any{"name": environment.Name, "description": environment.Description}
	if environment.ServerProtected() {
		body["protected"] = true // a server that predates the field ignores it
	}
	if environment.AccessProfileID != "" {
		body["accessProfileId"] = environment.AccessProfileID
	}
	if err := c.request(ctx, http.MethodPost, "/api/v1/environments", body, &created); err != nil {
		return nil, err
	}
	return &created, nil
}

func (c *HTTPClient) SetEnvironmentAccess(ctx context.Context, environment Environment, accessID string) (*Environment, error) {
	var updated Environment
	body := map[string]any{"name": environment.Name, "description": environment.Description, "accessProfileId": accessID}
	if err := c.request(ctx, http.MethodPut, "/api/v1/environments/"+strconv.Itoa(environment.ID), body, &updated); err != nil {
		return nil, err
	}
	return &updated, nil
}

func (c *HTTPClient) DeleteEnvironment(ctx context.Context, id int) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/environments/"+strconv.Itoa(id), nil, nil)
}

func (c *HTTPClient) GetAccessProfile(ctx context.Context, id string) (*AccessProfileDetail, error) {
	var profile AccessProfileDetail
	if err := c.get(ctx, managedPath("access-profiles", id), &profile); err != nil {
		return nil, err
	}
	return &profile, nil
}

// ListAgents returns every agent as the server sent it, as one page (shape:
// swagger agents.agentList); callers decode only the fields they need.
func (c *HTTPClient) ListAgents(ctx context.Context) (json.RawMessage, error) {
	agents, err := everyPage(bodyPages[json.RawMessage](ctx, c, "/api/v1/agents"))
	if err != nil {
		return nil, err
	}
	return json.Marshal(Page[json.RawMessage]{Items: agents})
}

func (c *HTTPClient) RevokeAgent(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodPost, "/api/v1/agents/"+url.PathEscape(id)+"/revoke", nil, nil)
}

func (c *HTTPClient) ControllerKey(ctx context.Context) (*ControllerKey, error) {
	var key ControllerKey
	if err := c.get(ctx, "/api/v1/agents/controller-key", &key); err != nil {
		return nil, err
	}
	return &key, nil
}
