package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// Finished work is deleted unless every age is 0, and run output is cleared by
// default on a new database only (ADR-119).
func TestRetentionWorkers(t *testing.T) {
	for name, tc := range map[string]struct {
		work   bootconfig.WorkRetentionConfig
		output time.Duration
		set    bool
		used   bool
		// want* say which sweepers run.
		wantWork, wantOutput bool
	}{
		"new database":             {work: bootconfig.WorkRetentionConfig{QuietChecks: time.Hour}, wantWork: true, wantOutput: true},
		"database in use":          {used: true},
		"output kept on purpose":   {set: true},
		"output age on a used one": {set: true, output: 24 * time.Hour, used: true, wantOutput: true},
		"runs only":                {work: bootconfig.WorkRetentionConfig{Runs: time.Hour}, set: true, wantWork: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(dir, "control.db")
			sqlitetest.Seed(t, path)
			cfg := bootconfig.Config{
				Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: path, ConnectTimeout: time.Second},
				EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes",
				WorkRetention:    tc.work, RunOutputRetention: tc.output, RunOutputRetentionSet: tc.set,
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			open := func() *Runtime {
				t.Helper()
				runtime, err := OpenControlManager(ctx, cfg)
				if err != nil {
					t.Fatalf("OpenControlManager(): %v", err)
				}
				return runtime
			}
			runtime := open()
			if tc.used {
				// What the migration leaves on a database that had users.
				if _, err := runtime.stores.DB.ExecContext(ctx, `DELETE FROM database_defaults`); err != nil {
					t.Fatal(err)
				}
				if err := runtime.Close(); err != nil {
					t.Fatal(err)
				}
				runtime = open()
			}
			defer func() {
				if err := runtime.Close(); err != nil {
					t.Errorf("close runtime: %v", err)
				}
			}()
			workers := runtime.backgroundWorkers()
			work := runtime.workSweeper != nil && slices.Contains(workers, workerLifecycle(runtime.workSweeper))
			output := runtime.outputSweeper != nil && slices.Contains(workers, workerLifecycle(runtime.outputSweeper))
			if work != tc.wantWork || output != tc.wantOutput {
				t.Fatalf("work sweeper %v, output sweeper %v; want %v, %v", work, output, tc.wantWork, tc.wantOutput)
			}
		})
	}
}
