package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

// ListSecrets returns every secret, page by page. A server without pages
// answers once and names no next one.
func (c *HTTPClient) ListSecrets(ctx context.Context) (json.RawMessage, error) {
	all, err := everyPage(headerPages[json.RawMessage](ctx, c, "/api/v1/secrets"))
	if err != nil {
		return nil, err
	}
	return json.Marshal(all)
}

// everyPage collects a list page by page. A server without pages answers once
// and names no next one.
func everyPage[T any](fetch func(query string) ([]T, string, error)) ([]T, error) {
	all, cursor := []T{}, ""
	for {
		query := url.Values{"limit": {"200"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		page, next, err := fetch(query.Encode())
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if next == "" {
			return all, nil
		}
		if next == cursor {
			return nil, errors.New("the server repeats a page of the list")
		}
		cursor = next
	}
}

// headerPages reads a list that is a plain array; the cursor is in a header.
func headerPages[T any](ctx context.Context, c *HTTPClient, path string) func(string) ([]T, string, error) {
	return func(query string) ([]T, string, error) {
		var page []T
		headers, err := c.exchange(ctx, http.MethodGet, path+"?"+query, nil, nil, &page)
		if err != nil {
			return nil, "", err
		}
		return page, headers.Get("X-Next-Cursor"), nil
	}
}

// bodyPages reads a list of the form {"items": [...], "nextCursor": "..."}.
func bodyPages[T any](ctx context.Context, c *HTTPClient, path string) func(string) ([]T, string, error) {
	return func(query string) ([]T, string, error) {
		var page Page[T]
		err := c.get(ctx, path+"?"+query, &page)
		return page.Items, page.NextCursor, err
	}
}
func (c *HTTPClient) CreateSecret(ctx context.Context, input json.RawMessage) (json.RawMessage, error) {
	return c.raw(ctx, http.MethodPost, "/api/v1/secrets", input)
}
func (c *HTTPClient) SecretVersions(ctx context.Context, id string) (json.RawMessage, error) {
	return c.raw(ctx, http.MethodGet, "/api/v1/secrets/"+url.PathEscape(id)+"/versions", nil)
}
func (c *HTTPClient) RotateSecret(ctx context.Context, id string, expected uint64, value string) (json.RawMessage, error) {
	return c.raw(ctx, http.MethodPost, "/api/v1/secrets/"+url.PathEscape(id)+"/rotate", map[string]any{"expectedVersion": expected, "value": value})
}
func (c *HTTPClient) RewrapSecrets(ctx context.Context, oldKeyID string, batchSize int) (json.RawMessage, error) {
	return c.raw(ctx, http.MethodPost, "/api/v1/secrets/rewrap", map[string]any{"oldKeyId": oldKeyID, "batchSize": batchSize})
}
func (c *HTTPClient) RetireSecretVersion(ctx context.Context, id string, version uint64) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/secrets/"+url.PathEscape(id)+"/versions/"+strconv.FormatUint(version, 10), nil, nil)
}
func (c *HTTPClient) DeleteSecret(ctx context.Context, id string) error {
	return c.request(ctx, http.MethodDelete, "/api/v1/secrets/"+url.PathEscape(id), nil, nil)
}
