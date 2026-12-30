package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// A Control Manager-only process fires schedules with the approval settings it
// was given (ADR-073 §6).
func TestControlManagerRunsTheScheduler(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	policy := domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour}
	sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
	runtime, err := OpenControlManager(ctx, bootconfig.Config{
		Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
		EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes", RunApproval: policy, RunOutputRetentionSet: true,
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
	if runtime.runApproval.MinTargets != policy.MinTargets || runtime.scheduler == nil {
		t.Fatalf("scheduler = %v, approval = %+v", runtime.scheduler, runtime.runApproval)
	}
	// The engine owns it: its kind is taken, and it has no loop of its own.
	if err := engine.Register(runtime.scheduler, runtime.scheduler.Settings()); !errors.Is(err, controlmanager.ErrDuplicateController) {
		t.Fatalf("registering the scheduler again = %v", err)
	}
	// The only loops the Control Manager adds beside the engine are the prober,
	// the session prune and the watch over silent hosts of join tokens.
	if _, loops := any(runtime.scheduler).(workerLifecycle); loops || len(runtime.backgroundWorkers()) != 3 ||
		runtime.backgroundWorkers()[0] != workerLifecycle(runtime.prober) ||
		runtime.backgroundWorkers()[1] != workerLifecycle(runtime.sessionPruner) ||
		runtime.backgroundWorkers()[2] != workerLifecycle(runtime.joinForgetter) {
		t.Fatalf("workers = %v", runtime.backgroundWorkers())
	}
	if keys, err := runtime.scheduler.List(ctx, controlmanager.ResourceKey{Kind: runtime.scheduler.Kind()}, 10); err != nil || len(keys) != 0 {
		t.Fatalf("an empty list = %v, %v", keys, err)
	}
}
