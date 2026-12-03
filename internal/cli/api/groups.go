package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// GroupClient is the Host Group surface of the managed API (ADR-071). A server
// that predates groups answers these calls with 404.
type GroupClient interface {
	ListHostGroups(ctx context.Context, cursor string) (Page[HostGroup], error)
	// GetHostGroup finds a group by ID or name.
	GetHostGroup(ctx context.Context, ref string) (*HostGroup, error)
	CreateHostGroup(ctx context.Context, name string, spec HostGroupSpec) (*HostGroup, error)
	UpdateHostGroup(ctx context.Context, id string, revision uint64, spec HostGroupSpec) (*HostGroup, error)
	DeleteHostGroup(ctx context.Context, id string, revision uint64) error
}

var _ GroupClient = (*HTTPClient)(nil)

// HostGroup is a saved selector and/or other groups. Includes holds group IDs.
type HostGroup struct {
	ID          string    `json:"id" yaml:"id"`
	Name        string    `json:"name" yaml:"name"`
	Description string    `json:"description,omitempty" yaml:"description,omitempty"`
	Selector    string    `json:"selector,omitempty" yaml:"selector,omitempty"`
	Includes    []string  `json:"includes" yaml:"includes"`
	Revision    uint64    `json:"revision" yaml:"revision"`
	CreatedAt   time.Time `json:"createdAt" yaml:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt" yaml:"updatedAt"`
}

// HostGroupSpec is the definition a caller writes; Includes takes IDs or names.
type HostGroupSpec struct {
	Description string   `json:"description,omitempty"`
	Selector    string   `json:"selector,omitempty"`
	Includes    []string `json:"includes,omitempty"`
}

func (c *HTTPClient) ListHostGroups(ctx context.Context, cursor string) (Page[HostGroup], error) {
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	var page Page[HostGroup]
	err := c.get(ctx, withQuery(managedPath("groups"), values), &page)
	return page, err
}

func (c *HTTPClient) GetHostGroup(ctx context.Context, ref string) (*HostGroup, error) {
	var group HostGroup
	if err := c.get(ctx, managedPath("groups", ref), &group); err != nil {
		return nil, err
	}
	return &group, nil
}

func (c *HTTPClient) CreateHostGroup(ctx context.Context, name string, spec HostGroupSpec) (*HostGroup, error) {
	body := struct {
		Name string `json:"name"`
		HostGroupSpec
	}{name, spec}
	var group HostGroup
	if err := c.request(ctx, http.MethodPost, managedPath("groups"), body, &group); err != nil {
		return nil, err
	}
	return &group, nil
}

// UpdateHostGroup replaces the whole definition at the given revision.
func (c *HTTPClient) UpdateHostGroup(ctx context.Context, id string, revision uint64, spec HostGroupSpec) (*HostGroup, error) {
	body := struct {
		ExpectedRevision uint64 `json:"expectedRevision"`
		HostGroupSpec
	}{revision, spec}
	var group HostGroup
	if err := c.request(ctx, http.MethodPut, managedPath("groups", id), body, &group); err != nil {
		return nil, err
	}
	return &group, nil
}

func (c *HTTPClient) DeleteHostGroup(ctx context.Context, id string, revision uint64) error {
	values := url.Values{"revision": {strconv.FormatUint(revision, 10)}}
	return c.request(ctx, http.MethodDelete, withQuery(managedPath("groups", id), values), nil, nil)
}
