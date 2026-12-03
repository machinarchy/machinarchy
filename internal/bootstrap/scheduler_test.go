package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/config"
	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain"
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
	runtime, err := OpenControlManager(ctx, config.Config{
		Database:         config.DatabaseConfig{Engine: config.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
		EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes", RunApproval: policy,
	})
	if err != nil {
		t.Fatalf("OpenControlManager(): %v", err)
	}
	defer func() {
		if err := runtime.Close(); err != nil {
			t.Errorf("close runtime: %v", err)
		}
	}()
	if _, err := runtime.NewControlManager(); err != nil {
		t.Fatal(err)
	}
	if runtime.runApproval.MinTargets != policy.MinTargets || runtime.scheduler == nil ||
		!slices.ContainsFunc(runtime.backgroundWorkers(), func(w workerLifecycle) bool { _, ok := w.(*controlmanager.Scheduler); return ok }) {
		t.Fatalf("scheduler = %v, approval = %+v, workers = %v", runtime.scheduler, runtime.runApproval, runtime.backgroundWorkers())
	}
	if err := runtime.scheduler.Once(ctx); err != nil {
		t.Fatalf("an empty sweep: %v", err)
	}
}
