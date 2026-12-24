package secret

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	"github.com/labstack/echo/v4"
	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

type denyAll struct{}

func (denyAll) AuthorizeSecretResolution(context.Context, secrets.ResolutionRequest) error {
	return secrets.ErrUnauthorized
}

func newRouter(t *testing.T, principal domain.Principal) (*echo.Echo, *secrets.Service) {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "s.db"))
	stores, err := store.Open(context.Background(), store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "s.db"),
		EncryptionSecret: "secret-handler-test-key-material-long-enough"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	service, err := secrets.New(stores.Secrets, &secrets.LocalProvider{KeyID: "k1", Key: bytes.Repeat([]byte{7}, 32)}, denyAll{})
	if err != nil {
		t.Fatal(err)
	}
	e := echo.New()
	group := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			middleware.SetPrincipal(c, principal)
			return next(c)
		}
	})
	service.SetPinChecker(stores.ResourceProfiles)
	RegisterRoutes(group, NewHandler(service, nil))
	return e, service
}

func do(e *echo.Echo, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	e.ServeHTTP(recorder, request)
	return recorder
}

// value is a real key, which the store requires; its second line is key body.
var value = func() string {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	block, err := ssh.MarshalPrivateKey(priv, "test")
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(block))
}()

func keyBody() string { return strings.Split(value, "\n")[1] }

// The Secret Store API is write-only: no response ever carries a value.
func TestSecretAPIIsWriteOnly(t *testing.T) {
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	e, _ := newRouter(t, owner)
	var responses []string
	record := func(r *httptest.ResponseRecorder) *httptest.ResponseRecorder {
		responses = append(responses, r.Body.String())
		return r
	}

	created := record(do(e, http.MethodPost, "/api/v1/secrets",
		`{"name":"deploy-key","purpose":"ssh-credential","value":`+mustJSON(value)+`}`))
	if created.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", created.Code, created.Body)
	}
	var meta struct {
		ID      string `json:"id"`
		Version uint64 `json:"version"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &meta); err != nil || meta.ID == "" {
		t.Fatalf("create response %s: %v", created.Body, err)
	}
	if meta.Version == 0 {
		meta.Version = 1
	}
	for _, request := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodGet, "/api/v1/secrets", "", http.StatusOK},
		{http.MethodGet, "/api/v1/secrets/" + meta.ID, "", http.StatusOK},
		{http.MethodGet, "/api/v1/secrets/" + meta.ID + "/versions", "", http.StatusOK},
		{http.MethodPost, "/api/v1/secrets/" + meta.ID + "/rotate", `{"expectedVersion":1,"value":` + mustJSON(value) + `}`, http.StatusCreated},
		{http.MethodPost, "/api/v1/secrets/" + meta.ID + "/rotate", `{"expectedVersion":1,"value":"stale"}`, http.StatusConflict},
		{http.MethodPost, "/api/v1/secrets/" + meta.ID + "/rotate", `{"value":"no precondition"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/secrets/" + meta.ID + "/rotate", `{`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/secrets", `{"name":"bad","purpose":"unknown","value":"x"}`, http.StatusBadRequest},
		{http.MethodPost, "/api/v1/secrets", `{`, http.StatusBadRequest},
		// k0 is not in the keyring, so nothing can be rewrapped from it.
		{http.MethodPost, "/api/v1/secrets/rewrap", `{"oldKeyId":"k0","batchSize":10}`, http.StatusServiceUnavailable},
		{http.MethodPost, "/api/v1/secrets/rewrap", `{`, http.StatusBadRequest},
		{http.MethodGet, "/api/v1/secrets/missing", "", http.StatusNotFound},
		{http.MethodDelete, "/api/v1/secrets/" + meta.ID, "", http.StatusNoContent},
	} {
		got := record(do(e, request.method, request.path, request.body))
		if got.Code != request.want {
			t.Errorf("%s %s = %d %s, want %d", request.method, request.path, got.Code, got.Body, request.want)
		}
	}
	// Deleting retires the secret: its metadata stays for the audit trail.
	if retired := record(do(e, http.MethodGet, "/api/v1/secrets/"+meta.ID, "")); retired.Code != http.StatusOK ||
		!strings.Contains(retired.Body.String(), `"retiredAt"`) {
		t.Fatalf("after delete: %d %s, want the metadata with retiredAt", retired.Code, retired.Body)
	}
	for _, body := range responses {
		if strings.Contains(body, keyBody()) || strings.Contains(body, "PRIVATE KEY") {
			t.Fatalf("a response carried secret material: %s", body)
		}
	}
}

// The service enforces the owner rule as well as the router.
func TestSecretAPIRefusesNonOwners(t *testing.T) {
	for _, principal := range []domain.Principal{
		{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator},
		{UserID: 3, WorkspaceID: 1, Role: domain.RoleReader},
		{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 9},
	} {
		e, _ := newRouter(t, principal)
		for _, request := range []struct{ method, path, body string }{
			{http.MethodGet, "/api/v1/secrets", ""},
			{http.MethodPost, "/api/v1/secrets", `{"name":"x","purpose":"ssh-credential","value":"v"}`},
			{http.MethodPost, "/api/v1/secrets/rewrap", `{"oldKeyId":"k0"}`},
		} {
			if got := do(e, request.method, request.path, request.body); got.Code != http.StatusForbidden {
				t.Errorf("%+v: %s %s = %d, want 403", principal, request.method, request.path, got.Code)
			}
		}
	}
}

func mustJSON(s string) string {
	data, _ := json.Marshal(s)
	return string(data)
}

type fakeOperationData struct {
	remaining []int64
	calls     int
	fail      bool
}

func (f *fakeOperationData) RewrapOperationData(context.Context, string, int) (int, int64, error) {
	if f.fail {
		return 0, 0, errors.New("boom")
	}
	f.calls++
	r := f.remaining[0]
	f.remaining = f.remaining[1:]
	return 1, r, nil
}

// S-07: one rewrap call also moves Operation data; done only when both are
// finished; a failure keeps the old key (503).
func TestRewrapCoversOperationData(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "r.db"))
	stores, err := store.Open(context.Background(), store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "r.db"),
		EncryptionSecret: "rewrap-test-secret-0123456789abcdef0123"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	service, err := secrets.New(stores.Secrets, &secrets.LocalProvider{KeyID: "k2", Key: bytes.Repeat([]byte{2}, 32),
		Previous: map[string][]byte{"k1": bytes.Repeat([]byte{1}, 32)}}, denyAll{})
	if err != nil {
		t.Fatal(err)
	}
	data := &fakeOperationData{remaining: []int64{3, 0}}
	e := echo.New()
	group := e.Group("/api/v1", func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			middleware.SetPrincipal(c, domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner})
			return next(c)
		}
	})
	RegisterRoutes(group, NewHandler(service, data))
	for i, want := range []string{`"done":false`, `"done":true`} {
		got := (do(e, http.MethodPost, "/api/v1/secrets/rewrap", `{"oldKeyId":"k1","batchSize":10}`))
		if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), want) || !strings.Contains(got.Body.String(), `"operationData":{"rewrapped":1`) {
			t.Fatalf("round %d: %d %s", i+1, got.Code, got.Body)
		}
	}
	data.fail = true
	if got := (do(e, http.MethodPost, "/api/v1/secrets/rewrap", `{"oldKeyId":"k1","batchSize":10}`)); got.Code != http.StatusServiceUnavailable {
		t.Fatalf("failed Operation data rewrap = %d", got.Code)
	}
}

// TestSecretAPIRefusesUnusableSSHKey: the answer says why a key was refused
// and does not repeat it.
func TestSecretAPIRefusesUnusableSSHKey(t *testing.T) {
	e, _ := newRouter(t, domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner})
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "c", []byte("marker-pass-4410"))
	if err != nil {
		t.Fatal(err)
	}
	encrypted := string(pem.EncodeToMemory(block))
	cases := map[string]struct{ value, want string }{
		"passphrase": {encrypted, "has a passphrase"},
		"damaged":    {"-----BEGIN OPENSSH PRIVATE KEY-----\nmarker-body-7781\n-----END OPENSSH PRIVATE KEY-----\n", "cannot be read"},
	}
	for name, tc := range cases {
		got := do(e, http.MethodPost, "/api/v1/secrets", `{"name":"k","purpose":"ssh-credential","value":`+mustJSON(tc.value)+`}`)
		body := got.Body.String()
		if got.Code != http.StatusBadRequest || !strings.Contains(body, tc.want) || !strings.Contains(body, `"invalid_request"`) {
			t.Fatalf("%s = %d %s", name, got.Code, body)
		}
		for _, leak := range []string{"marker-pass-4410", "marker-body-7781", "BEGIN OPENSSH"} {
			if strings.Contains(body, leak) {
				t.Fatalf("%s: answer repeats the key: %s", name, body)
			}
		}
	}
}

// A taken name is a 409 that says what to do, never a 500.
func TestSecretNameTaken(t *testing.T) {
	e, _ := newRouter(t, domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner})
	body, err := json.Marshal(secrets.Input{Name: "deploy-key", Purpose: secrets.PurposeSSHCredential, Value: value})
	if err != nil {
		t.Fatal(err)
	}
	if first := do(e, http.MethodPost, "/api/v1/secrets", string(body)); first.Code != http.StatusCreated {
		t.Fatalf("create = %d %s", first.Code, first.Body)
	}
	second := do(e, http.MethodPost, "/api/v1/secrets", string(body))
	got := second.Body.String()
	if second.Code != http.StatusConflict || !strings.Contains(got, `"code":"already_exists"`) ||
		!strings.Contains(got, "machinarchy secret delete ") || strings.Contains(got, keyBody()) {
		t.Fatalf("create under a taken name = %d %s", second.Code, got)
	}
}

// The list used to stop at 100 without a word.
func TestSecretListHasPages(t *testing.T) {
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	e, service := newRouter(t, owner)
	want := map[string]bool{}
	for i := range 101 {
		m, err := service.Create(t.Context(), owner, secrets.Input{Name: fmt.Sprintf("secret-%03d", i), Purpose: secrets.PurposeSSHCredential, Value: value})
		if err != nil {
			t.Fatal(err)
		}
		want[m.ID] = true
	}
	get := func(query string) ([]secrets.Metadata, string) {
		t.Helper()
		rec := do(e, http.MethodGet, "/api/v1/secrets"+query, "")
		var page []secrets.Metadata // still a plain list, which an older CLI reads
		if err := json.Unmarshal(rec.Body.Bytes(), &page); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("GET %q = %d, %v: %s", query, rec.Code, err, rec.Body.String())
		}
		return page, rec.Header().Get("X-Next-Cursor")
	}

	first, cursor := get("")
	if len(first) != 100 || cursor != first[99].ID {
		t.Fatalf("first page = %d secrets, cursor %q; want 100 and the last ID", len(first), cursor)
	}
	last, end := get("?cursor=" + cursor)
	if len(last) != 1 || end != "" {
		t.Fatalf("last page = %d secrets, cursor %q; want 1 and none", len(last), end)
	}
	for _, m := range append(first, last...) {
		if !want[m.ID] {
			t.Errorf("%s is listed twice or not a secret of the test", m.ID)
		}
		delete(want, m.ID)
	}
	if len(want) != 0 {
		t.Errorf("%d secrets are missing", len(want))
	}
	if exact, more := get("?limit=101"); len(exact) != 101 || more != "" {
		t.Errorf("limit=101 = %d secrets, cursor %q; want all and none", len(exact), more)
	}
	for _, query := range []string{"?limit=0", "?limit=201", "?limit=x", "?cursor=missing"} {
		if rec := do(e, http.MethodGet, "/api/v1/secrets"+query, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", query, rec.Code)
		}
	}
}
