package api

import (
	"context"
	"net/url"
)

// RightsInEnvironment is the role that counts in one environment, and where it
// comes from: "workspace", "environment" or "token".
type RightsInEnvironment struct {
	EnvironmentID int    `json:"environmentId" yaml:"environmentId"`
	Environment   string `json:"environment" yaml:"environment"`
	Role          string `json:"role" yaml:"role"`
	From          string `json:"from" yaml:"from"`
}

// RightsSubject is a member or an API token and what it may do.
type RightsSubject struct {
	Kind         string                `json:"kind" yaml:"kind"`
	ID           int                   `json:"id" yaml:"id"`
	Name         string                `json:"name" yaml:"name"`
	User         string                `json:"user,omitempty" yaml:"user,omitempty"`
	Role         string                `json:"role" yaml:"role"`
	Only         string                `json:"only,omitempty" yaml:"only,omitempty"`
	Limited      bool                  `json:"limited,omitempty" yaml:"limited,omitempty"`
	Environments []RightsInEnvironment `json:"environments" yaml:"environments"`
}

// RightsLine is one line of what a role may do.
type RightsLine struct {
	Text  string `json:"text" yaml:"text"`
	Needs string `json:"needs" yaml:"needs"`
	Where string `json:"where" yaml:"where"`
}

// Rights is who may do what, and what each role may do (ADR-131 §4).
type Rights struct {
	Items []RightsSubject `json:"items" yaml:"items"`
	May   []RightsLine    `json:"may" yaml:"may"`
}

// RightsClient reads who may do what.
type RightsClient interface {
	Rights(ctx context.Context, who, environment string) (*Rights, error)
}

// Rights reads every page of the list.
func (c *HTTPClient) Rights(ctx context.Context, who, environment string) (*Rights, error) {
	values := url.Values{}
	if who != "" {
		values.Set("who", who)
	}
	if environment != "" {
		values.Set("environment", environment)
	}
	all := &Rights{Items: []RightsSubject{}}
	for {
		var page struct {
			Rights
			NextCursor string `json:"nextCursor"`
		}
		if err := c.get(ctx, withQuery("/api/v1/rights", values), &page); err != nil {
			return nil, err
		}
		all.Items, all.May = append(all.Items, page.Items...), page.May
		// A cursor that does not move would ask for the same page for ever.
		if page.NextCursor == "" || page.NextCursor == values.Get("cursor") {
			return all, nil
		}
		values.Set("cursor", page.NextCursor)
	}
}
