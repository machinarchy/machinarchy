package agents

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type fakeStore struct {
	mu        sync.Mutex
	tokens    []resource.EnrollmentToken
	agents    []resource.Agent
	revokedBy int
	page      string
	next      string
	err       error
}

func (s *fakeStore) ListAgents(_ context.Context, cursor string, limit int) ([]resource.Agent, string, error) {
	s.page = cursor + "/" + strconv.Itoa(limit)
	return s.agents, s.next, s.err
}

func (s *fakeStore) CreateEnrollmentToken(_ context.Context, token resource.EnrollmentToken) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tokens = append(s.tokens, token)
	return nil
}

func (s *fakeStore) ListEnrollmentTokens(_ context.Context, cursor string, limit int) ([]resource.EnrollmentToken, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.page = cursor + "/" + strconv.Itoa(limit)
	return append([]resource.EnrollmentToken(nil), s.tokens...), s.next, s.err
}

func (s *fakeStore) RevokeEnrollmentToken(_ context.Context, id string, actorID int, _ time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, token := range s.tokens {
		if token.ID == id {
			s.revokedBy = actorID
			return nil
		}
	}
	return resource.ErrEnrollmentTokenNotFound
}

// router mounts the routes with the principal injected; the real router adds
// RequireOwner and RequireHuman to the owner group.
func router(store *fakeStore) *echo.Echo {
	e := echo.New()
	inject := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			middleware.SetPrincipal(c, domain.Principal{UserID: 42, WorkspaceID: 1, Role: domain.RoleOwner})
			return next(c)
		}
	}
	RegisterRoutes(e.Group("/api/v1", inject), NewHandler(store, nil, nil))
	return e
}

func call(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder
}

// The agent list shape is documented in swagger (agents.agentList); this pins
// the keys and checks that no key material or lease id is ever listed.
func TestListAgentsShapeHasNoKeyMaterial(t *testing.T) {
	now := time.Now()
	revoked := now.Add(-time.Hour)
	store := &fakeStore{agents: []resource.Agent{
		{ID: "agent-1", Hostname: "web-01", AgentVersion: "1.2.3", OS: "linux", Architecture: "amd64", Capabilities: []string{"shell.run"},
			PublicKey: ed25519.PublicKey("PUBLICKEYBYTES"), LeaseID: "LEASEID-SECRET", BoundHostID: "host-1", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now},
		{ID: "agent-2", Hostname: "web-02", LeaseExpiresAt: now.Add(time.Minute), RevokedAt: &revoked},
	}}
	got := call(router(store), http.MethodGet, "/api/v1/agents", "")
	if got.Code != http.StatusOK {
		t.Fatalf("list = %d %s", got.Code, got.Body)
	}
	body := got.Body.String()
	if strings.Contains(body, "LEASEID-SECRET") || strings.Contains(body, "PUBLICKEYBYTES") || strings.Contains(strings.ToLower(body), "publickey") {
		t.Fatalf("list leaks key material: %s", body)
	}
	var response struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(got.Body.Bytes(), &response); err != nil || len(response.Items) != 2 {
		t.Fatalf("response = %s (%v)", body, err)
	}
	for _, key := range []string{"id", "hostname", "agentVersion", "os", "architecture", "capabilities", "leaseExpiresAt", "registeredAt", "lastSeenAt", "connected"} {
		if _, ok := response.Items[0][key]; !ok {
			t.Errorf("agent lacks %q: %s", key, body)
		}
	}
	if _, bound := response.Items[1]["hostId"]; bound || response.Items[0]["hostId"] != "host-1" {
		t.Errorf("hostId wrong: %s", body)
	}
	if response.Items[0]["connected"] != true || response.Items[1]["connected"] != false || response.Items[1]["revokedAt"] == nil {
		t.Errorf("connected/revokedAt wrong: %s", body)
	}
}

func TestEnrollmentTokenEndpoints(t *testing.T) {
	store := &fakeStore{}
	e := router(store)

	created := call(e, http.MethodPost, "/api/v1/agents/enrollment-tokens", `{"hostname":"Web-01.Example","ttlSeconds":600}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.Code, created.Body)
	}
	var response struct {
		ID        string    `json:"id"`
		Token     string    `json:"token"`
		Hostname  string    `json:"hostname"`
		CreatedBy int       `json:"createdBy"`
		ExpiresAt time.Time `json:"expiresAt"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	stored := store.tokens[0]
	switch {
	case !strings.HasPrefix(response.Token, "mae_") || response.ID != stored.ID:
		t.Fatalf("response = %+v", response)
	case stored.Hash != resource.HashEnrollmentToken(response.Token):
		t.Fatal("the stored hash does not match the returned secret")
	case response.Hostname != "web-01.example" || response.CreatedBy != 42:
		t.Fatalf("hostname %q createdBy %d", response.Hostname, response.CreatedBy)
	case time.Until(response.ExpiresAt) > 10*time.Minute || time.Until(response.ExpiresAt) < 9*time.Minute:
		t.Fatalf("expiresAt %v, want in 10 minutes", response.ExpiresAt)
	}

	if empty := call(e, http.MethodPost, "/api/v1/agents/enrollment-tokens", ""); empty.Code != http.StatusCreated {
		t.Fatalf("create without a body = %d %s", empty.Code, empty.Body)
	}
	for name, body := range map[string]string{
		"bad hostname":  `{"hostname":"web_01"}`,
		"too long":      `{"ttlSeconds":90000}`,
		"negative":      `{"ttlSeconds":-1}`,
		"not JSON":      `{`,
		"unknown types": `{"ttlSeconds":"soon"}`,
	} {
		if got := call(e, http.MethodPost, "/api/v1/agents/enrollment-tokens", body); got.Code != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", name, got.Code)
		}
	}

	list := call(e, http.MethodGet, "/api/v1/agents/enrollment-tokens", "")
	if list.Code != http.StatusOK || bytes.Contains(list.Body.Bytes(), []byte(response.Token)) ||
		bytes.Contains(list.Body.Bytes(), []byte(stored.Hash)) || !bytes.Contains(list.Body.Bytes(), []byte(stored.ID)) {
		t.Fatalf("list = %d %s (it must name the token but never show its secret or hash)", list.Code, list.Body)
	}

	if got := call(e, http.MethodDelete, "/api/v1/agents/enrollment-tokens/"+stored.ID, ""); got.Code != http.StatusNoContent || store.revokedBy != 42 {
		t.Fatalf("revoke = %d (by %d)", got.Code, store.revokedBy)
	}
	if got := call(e, http.MethodDelete, "/api/v1/agents/enrollment-tokens/enr-unknown", ""); got.Code != http.StatusNotFound {
		t.Fatalf("revoke unknown = %d", got.Code)
	}
}

// fakeKeys is a SigningKeys with an active and, optionally, a next key.
type fakeKeys struct {
	pins   []string
	staged bool
	calls  []string
}

func (f *fakeKeys) PublicKeys() []string { return f.pins }
func (f *fakeKeys) List(context.Context) ([]resource.SigningKey, error) {
	return []resource.SigningKey{{ID: "k1", State: resource.SigningKeyActive, PublicKey: make(ed25519.PublicKey, 32), SecretID: "secret-must-not-leak"}}, nil
}
func (f *fakeKeys) Stage(_ context.Context, p domain.Principal) (resource.SigningKey, error) {
	f.calls = append(f.calls, fmt.Sprintf("stage by %d", p.UserID))
	if f.staged {
		return resource.SigningKey{}, resource.ErrSigningKeyStaged
	}
	f.staged = true
	return resource.SigningKey{ID: "k2", State: resource.SigningKeyNext, PublicKey: make(ed25519.PublicKey, 32)}, nil
}
func (f *fakeKeys) Activate(context.Context, domain.Principal) (resource.SigningKey, error) {
	f.calls = append(f.calls, "activate")
	if !f.staged {
		return resource.SigningKey{}, resource.ErrNoStagedSigningKey
	}
	f.staged = false
	return resource.SigningKey{ID: "k2", State: resource.SigningKeyActive, PublicKey: make(ed25519.PublicKey, 32)}, nil
}
func (f *fakeKeys) Discard(context.Context, domain.Principal) (resource.SigningKey, error) {
	f.calls = append(f.calls, "discard")
	if !f.staged {
		return resource.SigningKey{}, resource.ErrNoStagedSigningKey
	}
	f.staged = false
	return resource.SigningKey{ID: "k2", State: resource.SigningKeyRetired, PublicKey: make(ed25519.PublicKey, 32)}, nil
}

// AUDIT M-3: during a rotation the endpoint announces the next key, and
// publicKeys is the value agents pin.
func TestControllerKeyListsTheNextKeyDuringARotation(t *testing.T) {
	for _, tc := range []struct {
		keys SigningKeys
		want int
		body string
	}{
		{nil, http.StatusServiceUnavailable, ""},
		{&fakeKeys{pins: []string{"current"}}, http.StatusOK, `{"publicKey":"current","publicKeys":["current"]}`},
		{&fakeKeys{pins: []string{"current", "next"}}, http.StatusOK, `{"publicKey":"current","nextPublicKey":"next","publicKeys":["current","next"]}`},
	} {
		e := echo.New()
		RegisterRoutes(e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				middleware.SetPrincipal(c, domain.Principal{UserID: 42, WorkspaceID: 1, Role: domain.RoleOwner})
				return next(c)
			}
		}), NewHandler(&fakeStore{}, nil, tc.keys))
		recorder := call(e, http.MethodGet, "/api/v1/agents/controller-key", "")
		if recorder.Code != tc.want || (tc.body != "" && strings.TrimSpace(recorder.Body.String()) != tc.body) {
			t.Errorf("keys %v: %d %s", tc.keys, recorder.Code, recorder.Body)
		}
	}
}

// Phase 16: the owner stages, activates and discards signing keys; the
// secret reference never appears in a response.
func TestSigningKeyEndpoints(t *testing.T) {
	keys := &fakeKeys{pins: []string{"current"}}
	e := echo.New()
	inject := func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			middleware.SetPrincipal(c, domain.Principal{UserID: 42, WorkspaceID: 1, Role: domain.RoleOwner})
			return next(c)
		}
	}
	RegisterRoutes(e.Group("/api/v1", inject), NewHandler(&fakeStore{}, nil, keys))
	for _, step := range []struct {
		method, path string
		want         int
	}{
		{http.MethodPost, "/api/v1/agents/signing-keys/next/activate", http.StatusConflict},
		{http.MethodDelete, "/api/v1/agents/signing-keys/next", http.StatusConflict},
		{http.MethodPost, "/api/v1/agents/signing-keys/next", http.StatusCreated},
		{http.MethodPost, "/api/v1/agents/signing-keys/next", http.StatusConflict},
		{http.MethodPost, "/api/v1/agents/signing-keys/next/activate", http.StatusOK},
		{http.MethodPost, "/api/v1/agents/signing-keys/next", http.StatusCreated},
		{http.MethodDelete, "/api/v1/agents/signing-keys/next", http.StatusOK},
	} {
		if got := call(e, step.method, step.path, ""); got.Code != step.want {
			t.Fatalf("%s %s = %d %s, want %d", step.method, step.path, got.Code, got.Body, step.want)
		}
	}
	if keys.calls[2] != "stage by 42" {
		t.Fatalf("calls = %v", keys.calls)
	}
	list := call(e, http.MethodGet, "/api/v1/agents/signing-keys", "")
	if list.Code != http.StatusOK || !strings.Contains(list.Body.String(), `"publicKey":"`) || strings.Contains(list.Body.String(), "secret-must-not-leak") {
		t.Fatalf("list = %d %s", list.Code, list.Body)
	}
	off := echo.New()
	RegisterRoutes(off.Group("/api/v1", inject), NewHandler(&fakeStore{}, nil, nil))
	if got := call(off, http.MethodPost, "/api/v1/agents/signing-keys/next", ""); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("without a gateway = %d", got.Code)
	}
}

func TestAgentsAndEnrollmentTokensAreListedInPages(t *testing.T) {
	for _, path := range []string{"/api/v1/agents", "/api/v1/agents/enrollment-tokens"} {
		store := &fakeStore{next: "more"}
		got := call(router(store), http.MethodGet, path+"?cursor=c1&limit=2", "")
		var page struct {
			NextCursor string `json:"nextCursor"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &page); err != nil || got.Code != http.StatusOK || store.page != "c1/2" || page.NextCursor != "more" {
			t.Errorf("%s = %d %s (%v), the store got %q", path, got.Code, got.Body, err, store.page)
		}
		store.next = ""
		if got := call(router(store), http.MethodGet, path, ""); store.page != "/0" || strings.Contains(got.Body.String(), "nextCursor") {
			t.Errorf("%s without a page = %s, the store got %q", path, got.Body, store.page)
		}
		for _, query := range []string{"limit=x", "limit=-1", "limit=0"} {
			if got := call(router(store), http.MethodGet, path+"?"+query, ""); got.Code != http.StatusBadRequest {
				t.Errorf("%s?%s = %d, want 400", path, query, got.Code)
			}
		}
		store.err = fmt.Errorf("%w: invalid cursor", resource.ErrInvalidResource)
		if got := call(router(store), http.MethodGet, path+"?cursor=x", ""); got.Code != http.StatusBadRequest {
			t.Errorf("%s with a wrong cursor = %d, want 400", path, got.Code)
		}
	}
}

// ADR-135 §2: the server says which address agents use, when it knows one.
func TestAgentURLInAnswers(t *testing.T) {
	for url, want := range map[string]string{"": "", "https://ops.example.com:9443": `"agentUrl":"https://ops.example.com:9443"`} {
		e := echo.New()
		RegisterRoutes(e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
			return func(c echo.Context) error {
				middleware.SetPrincipal(c, domain.Principal{UserID: 42, WorkspaceID: 1, Role: domain.RoleOwner})
				return next(c)
			}
		}), NewHandler(&fakeStore{}, nil, &fakeKeys{pins: []string{"current"}}).WithAgentURL(url))
		for _, got := range []*httptest.ResponseRecorder{
			call(e, http.MethodPost, "/api/v1/agents/enrollment-tokens", ""),
			call(e, http.MethodGet, "/api/v1/agents/controller-key", ""),
		} {
			body := got.Body.String()
			if (want == "" && strings.Contains(body, "agentUrl")) || !strings.Contains(body, want) {
				t.Errorf("agent URL %q: %d %s", url, got.Code, body)
			}
		}
	}
}
