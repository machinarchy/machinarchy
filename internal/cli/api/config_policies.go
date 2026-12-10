package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// ConfigPolicyClient is the config policy surface of the managed API
// (ADR-089). A server that predates config policies answers with 404.
type ConfigPolicyClient interface {
	ListConfigPolicies(ctx context.Context, cursor string) (Page[ConfigPolicy], error)
	// GetConfigPolicy finds a config policy by ID or name.
	GetConfigPolicy(ctx context.Context, ref string) (*ConfigPolicy, error)
	CreateConfigPolicy(ctx context.Context, name, document string) (*ConfigPolicy, error)
	// PublishConfigPolicyRevision adds the revision after latest, the highest
	// the caller saw.
	PublishConfigPolicyRevision(ctx context.Context, id string, latest uint64, document string) (*ConfigPolicyRevision, error)
	ListConfigPolicyRevisions(ctx context.Context, ref, cursor string) (Page[ConfigPolicyRevision], error)
	GetConfigPolicyRevision(ctx context.Context, ref string, number uint64) (*ConfigPolicyRevision, error)
	DeleteConfigPolicy(ctx context.Context, id string, latest uint64) error
}

var _ ConfigPolicyClient = (*HTTPClient)(nil)

// ConfigPolicy is a named list of immutable revisions of rules.
type ConfigPolicy struct {
	ID             string    `json:"id" yaml:"id"`
	Name           string    `json:"name" yaml:"name"`
	LatestRevision uint64    `json:"latestRevision" yaml:"latestRevision"`
	CreatedAt      time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy      int       `json:"createdBy" yaml:"createdBy"`
}

// ConfigPolicyRevision is one revision; lists leave Document out.
type ConfigPolicyRevision struct {
	PolicyID  string    `json:"policyId" yaml:"policyId"`
	Number    uint64    `json:"number" yaml:"number"`
	Document  any       `json:"document,omitempty" yaml:"document,omitempty"`
	SHA256    string    `json:"sha256" yaml:"sha256"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy int       `json:"createdBy" yaml:"createdBy"`
}

func (c *HTTPClient) ListConfigPolicies(ctx context.Context, cursor string) (Page[ConfigPolicy], error) {
	var page Page[ConfigPolicy]
	err := c.get(ctx, cursorQuery(managedPath("config-policies"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigPolicy(ctx context.Context, ref string) (*ConfigPolicy, error) {
	var policy ConfigPolicy
	if err := c.get(ctx, managedPath("config-policies", ref), &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (c *HTTPClient) CreateConfigPolicy(ctx context.Context, name, document string) (*ConfigPolicy, error) {
	body := struct {
		Name     string `json:"name"`
		Document string `json:"document"`
	}{name, document}
	var policy ConfigPolicy
	if err := c.request(ctx, http.MethodPost, managedPath("config-policies"), body, &policy); err != nil {
		return nil, err
	}
	return &policy, nil
}

func (c *HTTPClient) PublishConfigPolicyRevision(ctx context.Context, id string, latest uint64, document string) (*ConfigPolicyRevision, error) {
	body := struct {
		ExpectedRevision uint64 `json:"expectedRevision"`
		Document         string `json:"document"`
	}{latest, document}
	var revision ConfigPolicyRevision
	if err := c.request(ctx, http.MethodPost, managedPath("config-policies", id, "revisions"), body, &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) ListConfigPolicyRevisions(ctx context.Context, ref, cursor string) (Page[ConfigPolicyRevision], error) {
	var page Page[ConfigPolicyRevision]
	err := c.get(ctx, cursorQuery(managedPath("config-policies", ref, "revisions"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetConfigPolicyRevision(ctx context.Context, ref string, number uint64) (*ConfigPolicyRevision, error) {
	var revision ConfigPolicyRevision
	if err := c.get(ctx, managedPath("config-policies", ref, "revisions", strconv.FormatUint(number, 10)), &revision); err != nil {
		return nil, err
	}
	return &revision, nil
}

func (c *HTTPClient) DeleteConfigPolicy(ctx context.Context, id string, latest uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(latest, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("config-policies", id), values), nil, nil)
}
