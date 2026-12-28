package runtimeconfig_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/runtimeconfig"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

var owner = domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}

func repository(t *testing.T) runtimeconfig.Repository {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "c.db"))
	stores, err := store.Open(context.Background(), store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "c.db"),
		EncryptionSecret: "runtime-config-test-key-material-long-enough"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores.RuntimeConfig
}

// applier records what it is asked to apply and can be told to refuse.
type applier struct {
	refuse    atomic.Bool
	prepared  atomic.Int64
	committed atomic.Int64
	rolled    atomic.Int64
}

func (a *applier) Prepare(_ context.Context, s runtimeconfig.Snapshot) (runtimeconfig.PreparedApply, error) {
	if a.refuse.Load() {
		return runtimeconfig.PreparedApply{}, errors.New("refused")
	}
	a.prepared.Store(int64(s.Revision.Revision))
	return runtimeconfig.PreparedApply{
		Commit:   func() error { a.committed.Store(int64(s.Revision.Revision)); return nil },
		Rollback: func() { a.rolled.Add(1) },
	}, nil
}

func newService(t *testing.T, repo runtimeconfig.Repository, appliers ...runtimeconfig.Applier) (*runtimeconfig.Service, *runtimeconfig.SnapshotManager) {
	t.Helper()
	snapshots, err := runtimeconfig.NewSnapshotManager(repo, "process-1", "api", appliers...)
	if err != nil {
		t.Fatal(err)
	}
	service, err := runtimeconfig.NewService(repo, snapshots)
	if err != nil {
		t.Fatal(err)
	}
	service.UseFreshCodes(&freshCodes{})
	return service, snapshots
}

// freshCodes stands in for the check of fresh codes.
type freshCodes struct {
	err   error
	asked int
}

func (f *freshCodes) SpendFreshCode(_ context.Context, _ domain.Principal, _ domain.SecondFactorUse) error {
	f.asked++
	return f.err
}

// Publishing and going back need a fresh code when they widen, and only then;
// a refusal changes nothing (ADR-123 §5).
func TestWideningNeedsAFreshCode(t *testing.T) {
	ctx := context.Background()
	service, _ := newService(t, repository(t))
	codes := &freshCodes{}
	service.UseFreshCodes(codes)
	defaults := runtimeconfig.Defaults()
	// The settings of the first start need none: nobody is there to ask.
	defaults.Operations.Enabled, defaults.Operations.AllowedPrograms = true, []string{"uptime", "df"}
	if err := service.Bootstrap(ctx, defaults); err != nil || codes.asked != 0 {
		t.Fatalf("bootstrap = %v, asked %d times", err, codes.asked)
	}
	narrow := defaults
	narrow.Operations.AllowedPrograms = []string{"uptime"}
	if _, err := service.Publish(ctx, owner, 1, narrow, ""); err != nil || codes.asked != 0 {
		t.Fatalf("narrower = %v, asked %d times", err, codes.asked)
	}
	unchanged := func(t *testing.T, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("error = %v, want %v", err, want)
		}
		if current, err := service.Current(ctx); err != nil || current.Revision != 2 {
			t.Fatalf("revision %d, %v; want nothing changed", current.Revision, err)
		}
	}
	codes.err = domain.ErrFreshCodeRequired
	_, err := service.Publish(ctx, owner, 2, defaults, "")
	unchanged(t, err, domain.ErrFreshCodeRequired)
	_, err = service.Rollback(ctx, owner, 2, 1, "")
	unchanged(t, err, domain.ErrFreshCodeRequired)

	// What is refused anyway uses up no code.
	codes.asked, codes.err = 0, nil
	_, err = service.Publish(ctx, owner, 1, defaults, "")
	unchanged(t, err, runtimeconfig.ErrConflict)
	broken := defaults
	broken.SSH.AllowedPorts = []int{0}
	_, err = service.Publish(ctx, owner, 2, broken, "")
	unchanged(t, err, runtimeconfig.ErrInvalid)
	if codes.asked != 0 {
		t.Fatalf("a refused change asked for %d codes", codes.asked)
	}
	service.UseFreshCodes(nil)
	_, err = service.Publish(ctx, owner, 2, defaults, "")
	unchanged(t, err, domain.ErrFreshCodeRequired)

	service.UseFreshCodes(codes)
	if rolled, err := service.Rollback(ctx, owner, 2, 1, ""); err != nil || rolled.Revision != 3 || codes.asked != 1 {
		t.Fatalf("rollback with a code = %+v, %v, asked %d times", rolled, err, codes.asked)
	}
}

func TestPublishAndRollback(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	first, second := &applier{}, &applier{}
	service, _ := newService(t, repo, first, second)
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	snapshot, ok := service.Snapshot()
	if !ok || snapshot.Revision.Revision != 1 || first.committed.Load() != 1 || second.committed.Load() != 1 {
		t.Fatalf("after bootstrap: snapshot %v (ok %v), commits %d %d", snapshot.Revision.Revision, ok, first.committed.Load(), second.committed.Load())
	}

	next := runtimeconfig.Defaults()
	next.Logging.Level = "debug"
	next.Features.SignupEnabled = true
	published, err := service.Publish(ctx, owner, 1, next, "enable signup")
	if err != nil || published.Revision != 2 {
		t.Fatalf("publish = %+v, %v", published, err)
	}
	if snapshot, _ := service.Snapshot(); !snapshot.Revision.Config.Features.SignupEnabled || snapshot.Revision.Revision != 2 {
		t.Fatal("the published revision was not applied to this process")
	}

	for name, tc := range map[string]struct {
		actor    domain.Principal
		expected uint64
		mutate   func(*runtimeconfig.Config)
		want     error
	}{
		"operator":        {domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator}, 2, nil, domain.ErrPermissionDenied},
		"reader":          {domain.Principal{UserID: 3, WorkspaceID: 1, Role: domain.RoleReader}, 2, nil, domain.ErrPermissionDenied},
		"owner API token": {domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 4}, 2, nil, domain.ErrPermissionDenied},
		"stale revision":  {owner, 1, nil, runtimeconfig.ErrConflict},
	} {
		candidate := next
		if tc.mutate != nil {
			tc.mutate(&candidate)
		}
		if _, err := service.Publish(ctx, tc.actor, tc.expected, candidate, ""); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", name, err, tc.want)
		}
	}
	invalid := next
	invalid.SSH.AllowedPorts = []int{0}
	if _, err := service.Publish(ctx, owner, 2, invalid, ""); err == nil {
		t.Fatal("an invalid configuration was published")
	}

	rolled, err := service.Rollback(ctx, owner, 2, 1, "undo")
	if err != nil || rolled.Revision != 3 || rolled.Config.Features.SignupEnabled || !strings.Contains(rolled.ChangeNote, "rollback to revision 1: undo") {
		t.Fatalf("rollback = %+v, %v", rolled, err)
	}
	if _, err := service.Rollback(ctx, domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator}, 3, 1, ""); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Fatalf("operator rollback = %v", err)
	}
	if _, err := service.Rollback(ctx, owner, 3, 99, ""); err == nil {
		t.Fatal("rollback to a missing revision succeeded")
	}

	current, err := service.Current(ctx)
	if err != nil || current.Revision != 3 {
		t.Fatalf("current = %d, %v", current.Revision, err)
	}
	if got, err := service.Get(ctx, 2); err != nil || got.ChangeNote != "enable signup" {
		t.Fatalf("get 2 = %+v, %v", got, err)
	}
	if list, err := service.List(ctx, 2, 0); err != nil || len(list) != 2 || list[0].Revision != 3 {
		t.Fatalf("list = %d revisions, %v", len(list), err)
	}
	statuses, err := service.Status(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].ProcessID != "process-1" || statuses[0].AppliedRevision != 3 {
		t.Fatalf("status = %+v, %v", statuses, err)
	}
}

// A participant that cannot prepare stops the revision everywhere in this
// process: the others roll back and the snapshot stays where it was.
func TestApplyIsAllOrNothing(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	willing, refusing := &applier{}, &applier{}
	service, snapshots := newService(t, repo, willing, refusing)
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	refusing.refuse.Store(true)
	next := runtimeconfig.Defaults()
	next.Logging.Level = "debug"
	if _, err := service.Publish(ctx, owner, 1, next, ""); !errors.Is(err, runtimeconfig.ErrApplyPending) {
		t.Fatalf("publish with a refusing participant = %v, want ErrApplyPending", err)
	}
	if snapshot, _ := snapshots.Current(); snapshot.Revision.Revision != 1 || snapshot.Revision.Config.Logging.Level == "debug" {
		t.Fatal("a refused revision became the current snapshot")
	}
	// Nothing was committed, so nothing is rolled back (Q-16).
	if willing.rolled.Load() != 0 || willing.committed.Load() != 1 {
		t.Fatalf("the willing participant: %d rollbacks, committed revision %d", willing.rolled.Load(), willing.committed.Load())
	}
	statuses, _ := service.Status(ctx)
	if len(statuses) != 1 || statuses[0].LastErrorClass != "apply_failed" || statuses[0].AttemptedRevision != 2 {
		t.Fatalf("status = %+v", statuses)
	}
	refusing.refuse.Store(false)
	if err := snapshots.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	if snapshot, _ := snapshots.Current(); snapshot.Revision.Revision != 2 {
		t.Fatal("the revision was not applied once every participant accepted it")
	}
}

// Snapshots are copies: a caller cannot change what other readers see.
func TestSnapshotsAreIsolated(t *testing.T) {
	ctx := context.Background()
	service, snapshots := newService(t, repository(t))
	defaults := runtimeconfig.Defaults()
	defaults.Operations.AllowedPrograms = []string{"uptime"}
	if err := service.Bootstrap(ctx, defaults); err != nil {
		t.Fatal(err)
	}
	first, _ := snapshots.Current()
	first.Revision.Config.Operations.AllowedPrograms[0] = "rm"
	if again, _ := snapshots.Current(); again.Revision.Config.Operations.AllowedPrograms[0] != "uptime" {
		t.Fatal("changing a returned snapshot changed the shared one")
	}
	var nilManager *runtimeconfig.SnapshotManager
	if _, ok := nilManager.Current(); ok {
		t.Fatal("a nil manager reported a snapshot")
	}
}

// Another process publishes; the watcher applies it without a restart.
func TestWatchAppliesRevisionsFromOtherProcesses(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	repo := repository(t)
	service, snapshots := newService(t, repo)
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- service.Watch(ctx, time.Hour) }()

	other, _ := newService(t, repo)
	next := runtimeconfig.Defaults()
	next.Features.SignupEnabled = true
	if _, err := other.Publish(ctx, owner, 1, next, "from another process"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if snapshot, _ := snapshots.Current(); snapshot.Revision.Revision == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the watcher did not apply the revision published elsewhere")
		}
		time.Sleep(50 * time.Millisecond) // polling a condition, not synchronising
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Watch returned %v after cancellation", err)
	}
	//nolint:staticcheck // a nil context must be refused, not dereferenced
	if err := snapshots.Run(nil, time.Second); err == nil {
		t.Fatal("Run accepted a nil context")
	}
}

func TestConstructorsAndChecksum(t *testing.T) {
	if _, err := runtimeconfig.NewService(nil, nil); err == nil {
		t.Fatal("a service without dependencies was created")
	}
	if _, err := runtimeconfig.NewSnapshotManager(nil, "p", "api"); err == nil {
		t.Fatal("a snapshot manager without a repository was created")
	}
	if _, err := runtimeconfig.NewSnapshotManager(repository(t), " ", "api"); err == nil {
		t.Fatal("a snapshot manager without a process ID was created")
	}
	a, err := runtimeconfig.Defaults().Checksum()
	if err != nil {
		t.Fatal(err)
	}
	changed := runtimeconfig.Defaults()
	changed.Logging.Level = "debug"
	b, _ := changed.Checksum()
	if a == "" || a == b {
		t.Fatalf("checksums %q and %q must differ for different configurations", a, b)
	}
	if again, _ := runtimeconfig.Defaults().Checksum(); again != a {
		t.Fatal("the checksum is not deterministic")
	}
	if err := (&runtimeconfig.Service{}).Bootstrap(context.Background(), runtimeconfig.Config{}); err == nil {
		t.Fatal("bootstrap accepted an invalid configuration")
	}
}

// F21-01: a restart-required setting is stored like any other, the response
// names it, hot-reloadable settings still apply at once, and Status shows
// which processes started without the new value.
func TestRestartRequiredSettingsArePublished(t *testing.T) {
	ctx := context.Background()
	repo := repository(t)
	service, snapshots := newService(t, repo, &applier{})
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	next := runtimeconfig.Defaults()
	next.ControlManager.ResyncSeconds = 60
	next.Operations.Workers++
	next.Logging.Level = "debug"
	published, err := service.Publish(ctx, owner, 1, next, "faster resync")
	if err != nil || published.Revision != 2 {
		t.Fatalf("publish = %+v, %v", published, err)
	}
	if want := []string{"controlManager.resyncSeconds", "operations.workers"}; !slices.Equal(published.RestartRequired, want) {
		t.Fatalf("restartRequired = %v, want %v", published.RestartRequired, want)
	}
	if got, err := service.Current(ctx); err != nil || got.Config.ControlManager.ResyncSeconds != 60 || len(got.RestartRequired) != 0 {
		t.Fatalf("stored revision = %+v, %v (restartRequired is a response field, not stored)", got, err)
	}
	if snapshot, _ := snapshots.Current(); snapshot.Revision.Config.Logging.Level != "debug" {
		t.Fatal("the hot-reloadable setting was not applied")
	}
	statuses, err := service.Status(ctx)
	if err != nil || len(statuses) != 1 || statuses[0].StartedRevision != 1 || statuses[0].AppliedRevision != 2 || !statuses[0].RestartPending {
		t.Fatalf("status after the change = %+v, %v (started with revision 1, restart pending)", statuses, err)
	}

	// A hot-only change leaves the process exactly as pending as before; a
	// rollback to the settings it started with ends the pending restart.
	if again, err := service.Publish(ctx, owner, 2, next, "same restart settings"); err != nil || len(again.RestartRequired) != 0 {
		t.Fatalf("a revision with no restart-required change = %+v, %v", again, err)
	}
	rolled, err := service.Rollback(ctx, owner, 3, 1, "back")
	if err != nil || !slices.Equal(rolled.RestartRequired, []string{"controlManager.resyncSeconds", "operations.workers"}) {
		t.Fatalf("rollback = %+v, %v", rolled, err)
	}
	if statuses, err := service.Status(ctx); err != nil || len(statuses) != 1 || statuses[0].RestartPending {
		t.Fatalf("status after rolling back to the startup settings = %+v, %v", statuses, err)
	}
}

// Production names the networks Hosts live on, at the start and later
// (ADR-099).
func TestRequiredAllowedCIDRsCannotBeEmptied(t *testing.T) {
	ctx := context.Background()
	service, _ := newService(t, repository(t))
	// Revision 1 is from before the list was required.
	if err := service.Bootstrap(ctx, runtimeconfig.Defaults()); err != nil {
		t.Fatal(err)
	}
	service.RequireAllowedCIDRs()

	listed := runtimeconfig.Defaults()
	listed.SSH.AllowedCIDRs = []string{"203.0.113.0/24"}
	if _, err := service.Publish(ctx, owner, 1, listed, "list"); err != nil {
		t.Fatal(err)
	}
	if err := service.Check(runtimeconfig.Defaults()); !errors.Is(err, runtimeconfig.ErrInvalid) {
		t.Errorf("check of an empty list = %v", err)
	}
	if _, err := service.Publish(ctx, owner, 2, runtimeconfig.Defaults(), "empty"); !errors.Is(err, runtimeconfig.ErrInvalid) {
		t.Errorf("publish of an empty list = %v", err)
	}
	if _, err := service.Rollback(ctx, owner, 2, 1, "back"); !errors.Is(err, runtimeconfig.ErrInvalid) {
		t.Errorf("rollback to an empty list = %v", err)
	}
}
