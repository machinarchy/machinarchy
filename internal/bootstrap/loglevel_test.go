package bootstrap

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

func TestLogLevelApplier(t *testing.T) {
	snapshot := runtimeconfig.Snapshot{}
	snapshot.Revision.Config.Logging.Level = "error"
	for _, tc := range []struct {
		name   string
		pinned bool
		want   slog.Level
	}{
		{"follows the stored level", false, slog.LevelError},
		{"pinned keeps the start level", true, slog.LevelDebug},
	} {
		t.Run(tc.name, func(t *testing.T) {
			level := &slog.LevelVar{}
			level.Set(slog.LevelDebug)
			prepared, err := logLevelApplier{level: level, pinned: tc.pinned}.Prepare(context.Background(), snapshot)
			if err != nil {
				t.Fatal(err)
			}
			if err := prepared.Commit(); err != nil {
				t.Fatal(err)
			}
			if got := level.Level(); got != tc.want {
				t.Fatalf("after commit level=%v, want %v", got, tc.want)
			}
			prepared.Rollback()
			if got := level.Level(); got != slog.LevelDebug {
				t.Fatalf("after rollback level=%v, want debug", got)
			}
		})
	}
}

func TestLogLevelVariableOverridesStoredLevelAtStartup(t *testing.T) {
	previous := processLogLevel.Level()
	t.Cleanup(func() { processLogLevel.Set(previous) })
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
	cfg := bootconfig.Config{
		Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
		EncryptionSecret: "log-level-test-secret-that-is-at-least-32-bytes",
		LogLevel:         "info",
	}
	start := func(cfg bootconfig.Config, want slog.Level) {
		t.Helper()
		// initializeProcess sets the level from the environment first.
		processLogLevel.Set(parseLogLevel(cfg.LogLevel))
		runtime, err := OpenControlManager(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := runtime.Close(); err != nil {
				t.Errorf("close runtime: %v", err)
			}
		}()
		if got := processLogLevel.Level(); got != want {
			t.Fatalf("level=%v, want %v", got, want)
		}
	}
	start(cfg, slog.LevelInfo) // seeds a new database with info
	cfg.LogLevel, cfg.LogLevelPinned = "debug", true
	start(cfg, slog.LevelDebug)
	cfg.LogLevelPinned = false
	start(cfg, slog.LevelInfo) // not pinned: the stored level applies
}
