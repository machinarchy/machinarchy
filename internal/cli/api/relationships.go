package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// RelationshipClient is the Host Relationship surface of the managed API
// (ADR-091). A server that predates relationships answers these calls with 404.
type RelationshipClient interface {
	// ListHostRelationships lists those naming host (a name or ID), or all
	// when it is empty.
	ListHostRelationships(ctx context.Context, host, cursor string) (Page[HostRelationship], error)
	CreateHostRelationship(ctx context.Context, from, to HostRelationshipEndSpec) (*HostRelationship, error)
	DeleteHostRelationship(ctx context.Context, id string) error
}

var _ RelationshipClient = (*HTTPClient)(nil)

// HostRelationship says that From depends on To.
type HostRelationship struct {
	ID        string              `json:"id" yaml:"id"`
	From      HostRelationshipEnd `json:"from" yaml:"from"`
	To        HostRelationshipEnd `json:"to" yaml:"to"`
	CreatedAt time.Time           `json:"createdAt" yaml:"createdAt"`
}

type HostRelationshipEnd struct {
	HostID  string `json:"hostId" yaml:"hostId"`
	Service string `json:"service,omitempty" yaml:"service,omitempty"`
}

// HostRelationshipEndSpec is one end as a caller writes it: Host is a name or
// an ID.
type HostRelationshipEndSpec struct {
	Host    string `json:"host"`
	Service string `json:"service,omitempty"`
}

func (c *HTTPClient) ListHostRelationships(ctx context.Context, host, cursor string) (Page[HostRelationship], error) {
	values := url.Values{}
	if host != "" {
		values.Set("host", host)
	}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	var page Page[HostRelationship]
	err := c.get(ctx, withQuery(managedPath("host-relationships"), values), &page)
	return page, err
}

func (c *HTTPClient) CreateHostRelationship(ctx context.Context, from, to HostRelationshipEndSpec) (*HostRelationship, error) {
	body := struct {
		From HostRelationshipEndSpec `json:"from"`
		To   HostRelationshipEndSpec `json:"to"`
	}{from, to}
	var relationship HostRelationship
	if err := c.request(ctx, http.MethodPost, managedPath("host-relationships"), body, &relationship); err != nil {
		return nil, err
	}
	return &relationship, nil
}

func (c *HTTPClient) DeleteHostRelationship(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, managedPath("host-relationships", id), nil, nil)
}
