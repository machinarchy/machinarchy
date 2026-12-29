package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// The SSH opt-in refreshes without an agent gateway, but not without an interval.
func TestFactsRefreshOfSSHHosts(t *testing.T) {
	for name, interval := range map[string]time.Duration{"unset": 0, "set": time.Hour} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
			runtime, err := OpenControlManager(ctx, bootconfig.Config{
				Database:             bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
				EncryptionSecret:     "control-manager-test-secret-that-is-at-least-32-bytes",
				FactsRefreshInterval: interval, FactsRefreshSSH: true,
			})
			if err != nil {
				t.Fatalf("OpenControlManager(): %v", err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Errorf("close runtime: %v", err)
				}
			}()
			if (runtime.factsRefresher != nil) != (interval > 0) {
				t.Fatalf("refresher = %v with interval %s", runtime.factsRefresher, interval)
			}
		})
	}
}

// The fact refresh of agent Hosts runs only with an interval and an agent gateway.
func TestFactsRefreshIsOffUnlessConfigured(t *testing.T) {
	for name, interval := range map[string]time.Duration{"unset": 0, "no agent gateway": time.Hour} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
			runtime, err := OpenControlManager(ctx, bootconfig.Config{
				Database:             bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
				EncryptionSecret:     "control-manager-test-secret-that-is-at-least-32-bytes",
				FactsRefreshInterval: interval, RunOutputRetentionSet: true,
			})
			if err != nil {
				t.Fatalf("OpenControlManager(): %v", err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Errorf("close runtime: %v", err)
				}
			}()
			// Only the always-on session prune and the watch over silent hosts
			// of join tokens run.
			if runtime.factsRefresher != nil || len(runtime.backgroundWorkers()) != 2 ||
				runtime.backgroundWorkers()[0] != workerLifecycle(runtime.sessionPruner) ||
				runtime.backgroundWorkers()[1] != workerLifecycle(runtime.joinForgetter) {
				t.Fatalf("workers = %v", runtime.backgroundWorkers())
			}
			// The datastore supports the refresh when it is on.
			if _, err := newFactsRefresher(runtime.stores, time.Hour, true, false, nil); err != nil {
				t.Fatalf("newFactsRefresher(): %v", err)
			}
		})
	}
}

// Configured refreshes run on the engine, each with its own metrics.
func TestControlManagerRunsTheRefreshes(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
	runtime, err := OpenControlManager(ctx, bootconfig.Config{
		Database:             bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
		EncryptionSecret:     "control-manager-test-secret-that-is-at-least-32-bytes",
		FactsRefreshInterval: time.Hour, FactsRefreshSSH: true,
	})
	if err != nil {
		t.Fatalf("OpenControlManager(): %v", err)
	}
	defer func() {
		if err := runtime.Close(); err != nil {
			t.Errorf("close runtime: %v", err)
		}
	}()
	engine, err := runtime.NewControlManager()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(runtime.factsRefresher, runtime.factsRefresher.Settings()); !errors.Is(err, controlmanager.ErrDuplicateController) {
		t.Fatalf("registering the refresh again = %v", err)
	}
	families, err := runtime.metrics.Gather()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, family := range families {
		if family.GetName() != "machinarchy_controlmanager_queue_depth" {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				got[label.GetValue()] = true
			}
		}
	}
	if !got["facts-refresh"] || !got["schedule"] || !got["host"] {
		t.Fatalf("controllers with metrics = %v", got)
	}
}
