package runtimeconfig_test

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	rc "github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/store/accounts"
	"github.com/machinarchy/machinarchy/internal/store/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/sqlite"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

type fixture struct {
	db   *sql.DB
	repo *runtimeconfig.Store
}

func openFixture(t *testing.T, path string) fixture {
	t.Helper()
	if err := os.Chmod(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, path)
	db, err := sqlite.OpenDB(sqlite.Config{DatabasePath: path})
	if err != nil {
		t.Fatal(err)
	}
	if err = sqlite.Configure(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if err = store.NewMigrator(db, store.EngineSQLite, nil).Up(context.Background()); err != nil {
		t.Fatal(err)
	}
	audit, err := accounts.New(db, sqldialect.SQLite, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	repo, err := runtimeconfig.New(db, sqldialect.SQLite, slog.Default(), audit.AppendAudit)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{db: db, repo: repo}
}

func TestConfigurationRevisionsConflictValidationHistoryAndOutbox(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "config.db"))
	defer f.db.Close()
	svc, manager := newConfigService(t, f.repo, "process-a")
	if err := svc.Bootstrap(ctx, rc.Defaults()); err != nil {
		t.Fatal(err)
	}
	initial, err := svc.Current(ctx)
	if err != nil || initial.Revision != 1 {
		t.Fatalf("initial revision=%+v err=%v", initial, err)
	}
	bad := initial.Config
	bad.Logging.Level = "trace"
	if err = bad.Validate(); !errors.Is(err, rc.ErrInvalid) {
		t.Fatalf("invalid config err=%v", err)
	}
	owner := domain.Principal{UserID: 7, WorkspaceID: 1, Role: domain.RoleOwner}
	next := initial.Config
	next.Logging.Level = "debug"
	published, err := svc.Publish(ctx, owner, 1, next, "raise verbosity")
	if err != nil || published.Revision != 2 {
		t.Fatalf("publish=%+v err=%v", published, err)
	}
	if _, err = svc.Publish(ctx, owner, 1, next, "stale"); !errors.Is(err, rc.ErrConflict) {
		t.Fatalf("stale write err=%v", err)
	}
	if _, err = svc.List(ctx, 20, 0); err != nil {
		t.Fatal(err)
	}
	history, err := svc.List(ctx, 20, 0)
	if err != nil || len(history) != 2 {
		t.Fatalf("history len=%d err=%v", len(history), err)
	}
	if _, err = svc.Rollback(ctx, owner, 2, 1, "revert"); err != nil {
		t.Fatal(err)
	}
	current, _ := svc.Current(ctx)
	if current.Revision != 3 || current.Config.Logging.Level != "info" {
		t.Fatalf("rollback did not create new revision: %+v", current)
	}
	var count int
	if err = f.db.QueryRow(`SELECT count(*) FROM outbox_events WHERE event_type=?`, "machinarchy.runtime-config.changed").Scan(&count); err != nil || count != 2 {
		t.Fatalf("config outbox count=%d err=%v", count, err)
	}
	if snap, ok := manager.Current(); !ok || snap.Revision.Revision != 3 {
		t.Fatalf("snapshot not advanced: %+v ok=%v", snap, ok)
	}
	var details string
	if err = f.db.QueryRow(`SELECT details FROM audit_events WHERE action='runtime_config.published' ORDER BY id DESC LIMIT 1`).Scan(&details); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(details, `"restored_from":"1"`) || strings.Contains(details, "revert") {
		t.Fatalf("rollback audit details = %s", details)
	}
}

func TestFailedSnapshotApplyKeepsLastGoodAndProcessRestartReloads(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "snapshot.db"))
	defer f.db.Close()
	if _, err := f.repo.Seed(ctx, rc.Defaults()); err != nil {
		t.Fatal(err)
	}
	shouldFail := false
	applier := failingApplier{fail: &shouldFail}
	manager, err := rc.NewSnapshotManager(f.repo, "process-a", "api", applier)
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	first, _ := manager.Current()
	changed := first.Revision.Config
	changed.Features.SignupEnabled = true
	if _, err = f.repo.Publish(ctx, 1, changed, 1, "enable signup", 0); err != nil {
		t.Fatal(err)
	}
	shouldFail = true
	if err = manager.Reload(ctx); err == nil {
		t.Fatal("expected injected apply failure")
	}
	still, _ := manager.Current()
	if still.Revision.Revision != 1 {
		t.Fatalf("last good snapshot lost: %d", still.Revision.Revision)
	}
	shouldFail = false
	if err = manager.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	applied, _ := manager.Current()
	if applied.Revision.Revision != 2 || !applied.Revision.Config.Features.SignupEnabled {
		t.Fatalf("revision was not recovered: %+v", applied)
	}
	newManager, err := rc.NewSnapshotManager(f.repo, "process-b", "control-manager")
	if err != nil {
		t.Fatal(err)
	}
	if err = newManager.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	restarted, _ := newManager.Current()
	if restarted.Revision.Revision != 2 {
		t.Fatalf("process restart loaded revision %d", restarted.Revision.Revision)
	}
}

func TestMissedConfigWakeupIsRecoveredFromOutboxAndPeriodicCheck(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := openFixture(t, filepath.Join(t.TempDir(), "missed.db"))
	defer f.db.Close()
	if _, err := f.repo.Seed(ctx, rc.Defaults()); err != nil {
		t.Fatal(err)
	}
	manager, err := rc.NewSnapshotManager(f.repo, "watcher", "api")
	if err != nil {
		t.Fatal(err)
	}
	if err = manager.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	go func() { _ = manager.Run(ctx, time.Hour) }()
	candidate := rc.Defaults()
	candidate.Features.SignupEnabled = true
	if _, err = f.repo.Publish(ctx, 1, candidate, 4, "missed notification simulation", 0); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if s, ok := manager.Current(); ok && s.Revision.Revision == 2 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("watcher did not observe persisted outbox notification")
}

type failingApplier struct{ fail *bool }

func (a failingApplier) Prepare(context.Context, rc.Snapshot) (rc.PreparedApply, error) {
	if *a.fail {
		return rc.PreparedApply{}, errors.New("synthetic prepare failure")
	}
	return rc.PreparedApply{}, nil
}

func newConfigService(t *testing.T, repo *runtimeconfig.Store, id string) (*rc.Service, *rc.SnapshotManager) {
	t.Helper()
	m, err := rc.NewSnapshotManager(repo, id, "api")
	if err != nil {
		t.Fatal(err)
	}
	s, err := rc.NewService(repo, m)
	if err != nil {
		t.Fatal(err)
	}
	return s, m
}

func TestProcessStatusUsesFreshHeartbeat(t *testing.T) {
	f := openFixture(t, filepath.Join(t.TempDir(), "status.db"))
	defer f.db.Close()
	now := time.Now().UTC()
	if err := f.repo.RecordProcessStatus(context.Background(), rc.ProcessStatus{ProcessID: "p1", Role: "api", AppliedRevision: 1, AttemptedRevision: 1, Heartbeat: now}); err != nil {
		t.Fatal(err)
	}
	rows, err := f.repo.ProcessStatuses(context.Background(), now.Add(-time.Minute))
	if err != nil || len(rows) != 1 {
		t.Fatalf("process statuses=%v err=%v", rows, err)
	}
}

// A stored time that cannot be read is an error, not the year 1.
func TestDamagedStoredTimeIsAnError(t *testing.T) {
	ctx := context.Background()
	f := openFixture(t, filepath.Join(t.TempDir(), "damaged.db"))
	defer f.db.Close()
	svc, _ := newConfigService(t, f.repo, "process-a")
	if err := svc.Bootstrap(ctx, rc.Defaults()); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if err := f.repo.RecordProcessStatus(ctx, rc.ProcessStatus{ProcessID: "p1", Role: "api", Heartbeat: now}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE runtime_config_process_status SET last_success='not a time', heartbeat='zzz'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.ProcessStatuses(ctx, now.Add(-time.Minute)); err == nil {
		t.Error("ProcessStatuses read a damaged time")
	}
	if _, err := f.db.Exec(`UPDATE runtime_config_revisions SET created_at='not a time'`); err != nil {
		t.Fatal(err)
	}
	if _, err := f.repo.Current(ctx); err == nil {
		t.Error("Current read a damaged time")
	}
	if _, err := f.repo.ListRevisions(ctx, 10, 0); err == nil {
		t.Error("ListRevisions read a damaged time")
	}
}
