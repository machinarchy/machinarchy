package bootstrap

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// TestAuthzDenialsAreAuditedEndToEnd drives the wired server: a reader's
// refused write lands in the trail once, repeats collapse, and a 401 or an
// allowed call adds nothing.
func TestAuthzDenialsAreAuditedEndToEnd(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sqlitetest.Seed(t, filepath.Join(dir, "d.db"))
	cfg := bootconfig.Config{
		ListenAddr: "127.0.0.1:0", Environment: bootconfig.Development, SignupEnabled: true,
		SessionSigningKey: "denial-operator-token-0123456789abcdef",
		EncryptionSecret:  "denial-encryption-secret-0123456789abcdef",
		ShutdownTimeout:   10 * time.Second,
		Database:          bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "d.db"), ConnectTimeout: time.Second, MaxOpenConns: 1, MaxIdleConns: 1},
		BootstrapAdmin:    bootconfig.BootstrapAdminConfig{Username: "admin", Email: "admin@example.test", Password: "denial-owner-secret-phrase"},
	}
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	server, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	c := apiClient{t: t, handler: server.Handler(), calls: new(int)}

	var owner, reader struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "denial-owner-secret-phrase"}, http.StatusOK, &owner)
	c.mustJSON(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "denyreader", "email": "dr@example.test",
		"password": "quiet-orchard-lantern-47"}, http.StatusCreated, &reader)

	denied := func() []domain.AuditEvent {
		var events []domain.AuditEvent
		c.mustJSON(http.MethodGet, "/api/v1/audit/events?action=authz.denied", owner.Token, nil, http.StatusOK, &events)
		return events
	}
	if got := denied(); len(got) != 0 {
		t.Fatalf("denials before any refusal: %+v", got)
	}
	for i := 0; i < 4; i++ {
		if status, _ := c.call(http.MethodPost, "/api/v1/environments", reader.Token, map[string]string{"name": "x"}); status != http.StatusForbidden {
			t.Fatalf("reader write = %d, want 403", status)
		}
	}
	c.call(http.MethodPost, "/api/v1/environments", "", map[string]string{"name": "x"}) // 401: not audited
	events := denied()
	if len(events) != 1 {
		t.Fatalf("denial events = %+v, want exactly 1", events)
	}
	e := events[0]
	if e.Outcome != domain.AuditOutcomeDenied || e.TargetID != string(domain.PermissionInventoryWrite) || e.ActorUsername != "denyreader" ||
		e.Details["route"] != "/api/v1/environments" || e.Details["via"] != "session" || e.Details["role"] != string(domain.RoleReader) {
		t.Errorf("event = %+v", e)
	}
	var verification domain.AuditVerification
	c.mustJSON(http.MethodGet, "/api/v1/audit/verify", owner.Token, nil, http.StatusOK, &verification)
	if !verification.Valid {
		t.Errorf("chain invalid: %+v", verification)
	}
}
