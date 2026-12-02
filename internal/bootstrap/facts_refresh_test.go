package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/config"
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
			runtime, err := OpenControlManager(ctx, config.Config{
				Database:             config.DatabaseConfig{Engine: config.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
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
			runtime, err := OpenControlManager(ctx, config.Config{
				Database:             config.DatabaseConfig{Engine: config.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
				EncryptionSecret:     "control-manager-test-secret-that-is-at-least-32-bytes",
				FactsRefreshInterval: interval,
			})
			if err != nil {
				t.Fatalf("OpenControlManager(): %v", err)
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Errorf("close runtime: %v", err)
				}
			}()
			if runtime.factsRefresher != nil || len(runtime.backgroundWorkers()) != 0 {
				t.Fatalf("workers = %v", runtime.backgroundWorkers())
			}
			// The datastore supports the refresh when it is on.
			if _, err := newFactsRefresher(runtime.stores, time.Hour, true, false, nil); err != nil {
				t.Fatalf("newFactsRefresher(): %v", err)
			}
		})
	}
}
