package bootstrap

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// TestStartWithoutAuditAnchorWarns opens the runtime of the API and of the
// Control Manager: production without an anchor sink warns once and starts.
func TestStartWithoutAuditAnchorWarns(t *testing.T) {
	for _, tc := range []struct {
		name        string
		open        func(context.Context, bootconfig.Config) (*Runtime, error)
		environment bootconfig.Environment
		sink        string
		warnings    int
	}{
		{"production API", Open, bootconfig.Production, bootconfig.AuditAnchorOff, 1},
		{"production Control Manager", OpenControlManager, bootconfig.Production, bootconfig.AuditAnchorOff, 1},
		{"production with an anchor", Open, bootconfig.Production, bootconfig.AuditAnchorFile, 0},
		{"development", Open, bootconfig.Development, bootconfig.AuditAnchorOff, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			database := filepath.Join(dir, "a.db")
			sqlitetest.Seed(t, database)
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
			t.Cleanup(func() { slog.SetDefault(previous) })

			cfg := bootconfig.Config{
				ListenAddr: "127.0.0.1:0", Environment: tc.environment,
				SessionSigningKey: "anchor-operator-token-0123456789abcdef",
				EncryptionSecret:  "anchor-encryption-secret-0123456789abcdef",
				ShutdownTimeout:   10 * time.Second,
				Database:          bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: database, ConnectTimeout: time.Second, MaxOpenConns: 1, MaxIdleConns: 1},
				AuditAnchor:       bootconfig.AuditAnchorConfig{Sink: tc.sink},
			}
			if cfg.AuditAnchor.Enabled() {
				cfg.AuditAnchor.File, cfg.AuditAnchor.Interval = filepath.Join(dir, "anchors.jsonl"), time.Minute
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			runtime, err := tc.open(ctx, cfg)
			if err != nil {
				t.Fatalf("the start was refused: %v", err)
			}
			if err := runtime.Close(); err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(logs.String(), "MACHINARCHY_AUDIT_ANCHOR_SINK"); got != tc.warnings {
				t.Errorf("the setting is named %d times, want %d:\n%s", got, tc.warnings, logs.String())
			}
		})
	}
}
