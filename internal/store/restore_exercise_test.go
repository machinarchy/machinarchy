package store_test

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

// The restore exercise (ADR-046, ADR-022; docs/operations.md "Backup and
// restore"): take a backup with the documented procedure, restore it into a
// fresh database, and prove the restored state is usable, not merely present.
// It checks the four things ADR-046 names for this build: the schema is
// accepted, the audit chain verifies with the recorded head, a canary secret
// decrypts with the matching key (and not with another), and events that were
// never delivered are delivered again. Operation uncertainty after a restore
// is the existing lease-expiry path (docs/operations.md, High availability).
//
// SQLite always runs (VACUUM INTO, the documented backup). PostgreSQL runs when
// MACHINARCHY_TEST_POSTGRES_URL is set and pg_dump and psql are on PATH, or in
// MACHINARCHY_TEST_PG_BIN_DIR; their major version must be at least the
// server's. MACHINARCHY_REQUIRE_POSTGRES_TESTS=1 turns a missing tool into a
// failure.
func TestRestoreExercise(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) { restoreExercise(t, newFixture(t, engine)) })
	}
}

const restoreCanary = "restore-canary-value-0001"

func restoreExercise(t *testing.T, f *fixture) {
	ctx := context.Background()
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}

	// Populate: audit events (user, token), a canary secret, outbox events.
	f.member(t, "restore-operator", domain.RoleOperator)
	canary := newCanaryService(t, f.stores)
	meta, err := canary.Create(ctx, owner, secrets.Input{Name: "restore-canary", Purpose: secrets.PurposeSSHCredential, Value: restoreCanary})
	if err != nil {
		t.Fatalf("create canary secret: %v", err)
	}
	workspace := f.newWorkspace(t, "restore-workspace")
	now := time.Now().UTC()
	host, err := resource.NewHost(workspace, 0, "restore-host", nil, resource.HostSpec{}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.UpdateHostSpec(ctx, workspace, host.Metadata.ID, 1, 1,
		resource.HostSpec{Presence: resource.PresenceAbsent}, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	// Deliver the first event, leave the second pending: the backup must keep
	// both facts (delivered stays delivered, pending is delivered after restore).
	claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "before-backup", now.Add(2*time.Second), time.Minute, 1)
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim before backup = %d, %v", len(claimed), err)
	}
	if err := f.stores.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, "before-backup", claimed[0].Envelope.ID, now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	delivered := claimed[0].Envelope.ID

	before, err := f.stores.Audit.VerifyAuditChain(ctx, 1)
	if err != nil || !before.Valid || before.Events == 0 {
		t.Fatalf("audit chain before backup = %+v, %v", before, err)
	}

	// Back up with the documented procedure, then restore into a new database.
	restored := f.backupAndRestore(t)
	stores, err := store.Open(ctx, restored)
	if err != nil {
		t.Fatalf("open restored database (schema check): %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })

	// Audit chain: same length and head as recorded before the backup.
	after, err := stores.Audit.VerifyAuditChain(ctx, 1)
	if err != nil || !after.Valid || after.Events != before.Events || after.HeadHash != before.HeadHash {
		t.Fatalf("audit chain after restore = %+v, %v; want %+v", after, err, before)
	}

	// Secret decryption: the canary opens with the matching key ...
	resolve := func(s *secrets.Service) (string, error) {
		value, err := s.Resolve(ctx, secrets.ResolutionRequest{WorkloadID: secrets.WorkloadControlManager, Ref: secrets.Ref{ID: meta.ID, Version: 1},
			Purpose: secrets.PurposeSSHCredential, WorkspaceID: 1, AccessProfileID: "profile", AccessProfileRevision: 1, HostID: "host"})
		return string(value), err
	}
	if value, err := resolve(newCanaryService(t, stores)); err != nil || value != restoreCanary {
		t.Fatalf("canary after restore = %q, %v; want it to decrypt", value, err)
	}
	// ... and does not open with a different key, so a restore without the
	// matching key set is detected by this check rather than by a failed run.
	wrong := wrongKeyStores(t, restored)
	if value, err := resolve(newCanaryService(t, wrong)); err == nil {
		t.Fatalf("canary decrypted with the wrong key: %q", value)
	}

	// Outbox replay: the delivered event stays delivered, the pending one is
	// delivered again.
	pending, err := stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "after-restore", time.Now().UTC().Add(time.Minute), time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(pending) != 1 || pending[0].Envelope.ID == delivered || pending[0].Envelope.Type != eventing.HostDeletionRequested {
		t.Fatalf("outbox replay after restore = %+v; want only the undelivered host deletion event", pending)
	}
}

func newCanaryService(t *testing.T, stores *store.Stores) *secrets.Service {
	t.Helper()
	service, err := secrets.New(stores.Management, stores.Keys, allowResolution{})
	if err != nil {
		t.Fatal(err)
	}
	return service
}

// wrongKeyStores opens the restored database with a different encryption
// secret, as an operator would after restoring without the matching keyring.
func wrongKeyStores(t *testing.T, cfg store.Config) *store.Stores {
	t.Helper()
	cfg.EncryptionSecret = "a-different-secret-with-more-than-thirty-two-bytes"
	cfg.Keys = nil
	stores, err := store.Open(context.Background(), cfg)
	if err != nil {
		t.Fatalf("open restored database with another key: %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores
}

// backupAndRestore takes a backup of the fixture's database and restores it
// into a new one, returning the config that opens the restored copy. The
// fixture's key material is reused: the key set is backed up separately.
func (f *fixture) backupAndRestore(t *testing.T) store.Config {
	t.Helper()
	if f.engine == store.EngineSQLite {
		dir := t.TempDir()
		// #nosec G302 -- Directories require execute permission for traversal.
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		backup := filepath.Join(dir, "backup.db")
		// VACUUM INTO writes a transactionally consistent copy with the WAL
		// applied; copying the .db file alone while the server runs is not.
		if _, err := f.stores.DB.Exec(`VACUUM INTO ?`, backup); err != nil {
			t.Fatalf("VACUUM INTO: %v", err)
		}
		if err := os.Chmod(backup, 0o600); err != nil {
			t.Fatal(err)
		}
		cfg := f.cfg
		cfg.SQLitePath = backup
		return cfg
	}
	return f.restorePostgres(t)
}

func (f *fixture) restorePostgres(t *testing.T) store.Config {
	t.Helper()
	dump, psql := pgTool(t, "pg_dump"), pgTool(t, "psql")
	parsed, err := url.Parse(f.cfg.PostgresURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := parsed.Query().Get("search_path")
	if schema == "" {
		t.Fatal("fixture URL has no search_path")
	}
	// The tools take a plain libpq URL; search_path is a pgx runtime parameter.
	plain := *parsed
	query := plain.Query()
	query.Del("search_path")
	plain.RawQuery = query.Encode()

	out, err := exec.Command(dump, "--dbname", plain.String(), "--schema", schema, "--no-owner", "--no-privileges").Output()
	if err != nil {
		t.Fatalf("pg_dump: %v", commandOutput(err))
	}
	restoredSchema := schema + "_restored"
	admin, err := sql.Open("pgx", plain.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA IF EXISTS ` + restoredSchema + ` CASCADE`)
		_ = admin.Close()
	})
	script := strings.ReplaceAll(string(out), schema, restoredSchema)
	cmd := exec.Command(psql, "--dbname", plain.String(), "--set", "ON_ERROR_STOP=1", "--quiet", "--file", "-")
	cmd.Stdin = strings.NewReader(script)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("restore with psql: %v\n%s", err, out)
	}
	restored := query
	restored.Set("search_path", restoredSchema)
	plain.RawQuery = restored.Encode()
	cfg := f.cfg
	cfg.PostgresURL = plain.String()
	return cfg
}

func pgTool(t *testing.T, name string) string {
	t.Helper()
	if dir := os.Getenv("MACHINARCHY_TEST_PG_BIN_DIR"); dir != "" {
		return filepath.Join(dir, name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		if os.Getenv("MACHINARCHY_REQUIRE_POSTGRES_TESTS") != "" {
			t.Fatalf("%s is required for the PostgreSQL restore exercise: %v", name, err)
		}
		t.Skipf("%s not found on PATH; set MACHINARCHY_TEST_PG_BIN_DIR", name)
	}
	return path
}

func commandOutput(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return errors.New(err.Error() + ": " + string(bytes.TrimSpace(exit.Stderr)))
	}
	return err
}
