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
	all, cursor := []json.RawMessage{}, ""
	for {
		query := url.Values{"limit": {"200"}}
		if cursor != "" {
			query.Set("cursor", cursor)
		}
		var page []json.RawMessage
		headers, err := c.exchange(ctx, http.MethodGet, "/api/v1/secrets?"+query.Encode(), nil, nil, &page)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		next := headers.Get("X-Next-Cursor")
		if next == "" {
			return json.Marshal(all)
		}
		if next == cursor {
			return nil, errors.New("the server repeats a page of the secrets list")
		}
		cursor = next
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
