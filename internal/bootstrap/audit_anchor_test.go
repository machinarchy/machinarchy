package bootstrap

import (
	"bytes"
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/anchorcheck"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// TestAuditAnchorEndToEnd runs the wired runtime with a file sink: the job
// anchors the head, the anchors verify against the trail, tampering and tail
// removal are caught, and a required anchor holds back a prune until it exists.
func TestAuditAnchorEndToEnd(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	anchorFile := filepath.Join(dir, "anchors.jsonl")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sqlitetest.Seed(t, filepath.Join(dir, "a.db"))
	cfg := bootconfig.Config{
		ListenAddr: "127.0.0.1:0", Environment: bootconfig.Development, SignupEnabled: true,
		SessionSigningKey: "anchor-operator-token-0123456789abcdef",
		EncryptionSecret:  "anchor-encryption-secret-0123456789abcdef",
		ShutdownTimeout:   10 * time.Second,
		Database:          bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "a.db"), ConnectTimeout: time.Second, MaxOpenConns: 1, MaxIdleConns: 1},
		BootstrapAdmin:    bootconfig.BootstrapAdminConfig{Username: "admin", Email: "admin@example.test", Password: "anchor-owner-secret-phrase"},
		AuditAnchor:       bootconfig.AuditAnchorConfig{Sink: bootconfig.AuditAnchorFile, File: anchorFile, Interval: time.Minute, Required: true},
	}
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	if runtime.anchorer == nil || runtime.anchorGuard == nil {
		t.Fatal("a configured sink must build the job and, when required, the guard")
	}
	server, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	c := apiClient{t: t, handler: server.Handler(), calls: new(int)}

	var owner struct {
		Token string `json:"token"`
	}
	c.mustJSON(http.MethodPost, "/api/auth/login", "", map[string]string{"username": "admin", "password": "anchor-owner-secret-phrase"}, http.StatusOK, &owner)
	c.call(http.MethodPost, "/api/auth/signup", "", map[string]string{"username": "anchorgrow", "email": "ag@example.test", "password": "quiet-orchard-lantern-47"})

	// A required anchor that never ran holds back the owner's prune.
	prune := map[string]any{"beforeId": 2, "archiveHeadHash": strings.Repeat("a", 64), "archiveCount": 1}
	status, body := c.call(http.MethodPost, "/api/v1/audit/prune", owner.Token, prune)
	if status != http.StatusConflict || !strings.Contains(string(body), "anchor is behind") {
		t.Fatalf("prune before any anchor = %d %s, want 409 anchor is behind", status, body)
	}

	if err := runtime.anchorer.Once(ctx); err != nil {
		t.Fatalf("anchor job: %v", err)
	}
	status, body = c.call(http.MethodPost, "/api/v1/audit/prune", owner.Token, prune)
	if strings.Contains(string(body), "anchor is behind") {
		t.Fatalf("prune with a fresh anchor was still held back: %d %s", status, body)
	}

	data, err := os.ReadFile(anchorFile)
	if err != nil {
		t.Fatal(err)
	}
	records, err := anchorcheck.Parse(bytes.NewReader(data))
	if err != nil || len(records) != 1 {
		t.Fatalf("anchors = %+v, %v", records, err)
	}
	var events []domain.AuditEvent
	c.mustJSON(http.MethodGet, "/api/v1/audit/events?limit=500", owner.Token, nil, http.StatusOK, &events)
	trail := anchorcheck.Chain{Hashes: map[int64]string{}}
	for _, e := range events {
		trail.Hashes[e.ID] = e.Hash
		trail.Head = max(trail.Head, e.ID)
	}
	if got := anchorcheck.Verify(records[0].WorkspaceID, records, trail); !got.OK() || got.Checked != 1 {
		t.Fatalf("anchors against the trail: %+v", got)
	}
	// The anchor holds the real head, so cutting the newest events is visible.
	if records[0].EventID != trail.Head || records[0].Hash != trail.Hashes[trail.Head] {
		t.Fatalf("anchor %+v does not match the head %d", records[0], trail.Head)
	}
	cut := trail
	cut.Head = records[0].EventID - 1
	delete(cut.Hashes, records[0].EventID)
	if got := anchorcheck.Verify(records[0].WorkspaceID, records, cut); got.OK() {
		t.Error("a removed tail event went unnoticed")
	}
	// An unchanged head is not anchored again.
	if err := runtime.anchorer.Once(ctx); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(anchorFile); !bytes.Equal(again, data) {
		t.Error("an unchanged head was anchored twice")
	}
}
