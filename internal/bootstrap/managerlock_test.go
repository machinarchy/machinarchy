package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store/sqlite"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

func TestSecondControlManagerOnOneSQLiteFileIsRefused(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(dir, alias); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	open := func(path string) *Runtime {
		t.Helper()
		runtime, err := OpenControlManager(ctx, bootconfig.Config{
			Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: path, ConnectTimeout: time.Second},
			EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes",
		})
		if err != nil {
			t.Fatalf("OpenControlManager(): %v", err)
		}
		t.Cleanup(func() {
			if err := runtime.Close(); err != nil {
				t.Errorf("close runtime: %v", err)
			}
		})
		return runtime
	}
	path := filepath.Join(dir, "control.db")
	sqlitetest.Seed(t, path)

	first := open(path)
	if _, err := first.NewControlManager(); err != nil {
		t.Fatalf("first NewControlManager(): %v", err)
	}
	// Opening the database stays allowed: a separate API process shares it.
	second := open(path)
	if _, err := second.NewControlManager(); !errors.Is(err, sqlite.ErrManagerRunning) {
		t.Fatalf("second NewControlManager() error = %v, want ErrManagerRunning", err)
	}
	aliased := open(filepath.Join(alias, "control.db"))
	if _, err := aliased.NewControlManager(); !errors.Is(err, sqlite.ErrManagerRunning) {
		t.Fatalf("NewControlManager() through a symlinked directory error = %v, want ErrManagerRunning", err)
	}
	info, err := os.Stat(path + ".manager.lock")
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("lock file = %v, %v; want mode 0600", info, err)
	}

	if err := first.Close(); err != nil {
		t.Fatalf("close first runtime: %v", err)
	}
	if _, err := second.NewControlManager(); err != nil {
		t.Fatalf("NewControlManager() after the first closed: %v", err)
	}
}
