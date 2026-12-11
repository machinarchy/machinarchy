package store_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store"
)

// The restore exercise (ADR-046, ADR-022; docs/operator/maintenance.md "Backup and
// restore"): take a backup with the documented procedure, restore it into a
// fresh database, and prove the restored state is usable, not merely present.
// It checks the four things ADR-046 names for this build: the schema is
// accepted, the audit chain verifies with the recorded head, a canary secret
// decrypts with the matching key (and not with another), and events that were
// never delivered are delivered again. Operation uncertainty after a restore
// is the existing lease-expiry path (docs/operator/deploy.md, High availability).
//
// SQLite always runs (VACUUM INTO, the documented backup). PostgreSQL runs when
// MACHINARCHY_TEST_POSTGRES_URL is set and pg_dump and pg_restore are on PATH,
// or in MACHINARCHY_TEST_PG_BIN_DIR; their major version must be at least the
// server's, and the URL's user must be able to create a database.
// MACHINARCHY_REQUIRE_POSTGRES_TESTS=1 turns a missing tool into a failure.
//
// MACHINARCHY_RESTORE_HOSTS=N adds a dataset sized for N hosts (seedRestoreScale)
// and logs how long each step takes, to measure recovery times
// (docs/operator/maintenance.md, "Measured backup and restore times"). Allow it a long
// -timeout and several times the database size of free disk.
func TestRestoreExercise(t *testing.T) {
	for _, engine := range availableEngines(t) {
		t.Run(engine, func(t *testing.T) { restoreExercise(t, newFixture(t, engine)) })
	}
}

const restoreCanary = "restore-canary-value-0001"

func restoreExercise(t *testing.T, f *fixture) {
	ctx := context.Background()
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}

	// The large dataset goes first, so its events are delivered before the
	// exercise sets up the ones it checks.
	if hosts := restoreScaleHosts(t); hosts > 0 {
		f.seedRestoreScale(t, hosts)
	}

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
	if err := f.stores.ResourceHosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        workspace,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   1,
		ExpectedGeneration: 1,
		Spec:               resource.HostSpec{Presence: resource.PresenceAbsent},
		Now:                now.Add(time.Second),
	}); err != nil {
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

	counts := restoreRowCounts(t, f.stores.DB)

	started := time.Now()
	before, err := f.stores.Audit.VerifyAuditChain(ctx, 1)
	t.Logf("audit verify before backup: %d events in %s", before.Events, time.Since(started))
	if err != nil || !before.Valid || before.Events == 0 {
		t.Fatalf("audit chain before backup = %+v, %v", before, err)
	}

	// Back up with the documented procedure, then restore into a new database.
	restored := f.backupAndRestore(t)
	started = time.Now()
	stores, err := store.Open(ctx, restored)
	if err != nil {
		t.Fatalf("open restored database (schema check): %v", err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	t.Logf("open restored database: %s", time.Since(started))
	if got := restoreRowCounts(t, stores.DB); got != counts {
		t.Fatalf("rows after restore = %+v; want %+v", got, counts)
	}

	// Audit chain: same length and head as recorded before the backup.
	started = time.Now()
	after, err := stores.Audit.VerifyAuditChain(ctx, 1)
	t.Logf("audit verify after restore: %s", time.Since(started))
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
		var size int64
		query := `SELECT page_count * page_size FROM pragma_page_count(), pragma_page_size()`
		if err := f.stores.DB.QueryRow(query).Scan(&size); err != nil {
			t.Fatalf("database size: %v", err)
		}
		// VACUUM INTO writes a transactionally consistent copy with the WAL
		// applied; copying the .db file alone while the server runs is not.
		started := time.Now()
		if _, err := f.stores.DB.Exec(`VACUUM INTO ?`, backup); err != nil {
			t.Fatalf("VACUUM INTO: %v", err)
		}
		t.Logf("backup (VACUUM INTO): %s; database %s, backup %s", time.Since(started), mebibytes(size), fileSize(t, backup))
		// Restore as documented: copy the backup to the configured path.
		cfg := f.cfg
		cfg.SQLitePath = filepath.Join(dir, "restored.db")
		started = time.Now()
		copyPrivateFile(t, backup, cfg.SQLitePath)
		t.Logf("restore (file copy): %s", time.Since(started))
		return cfg
	}
	return f.restorePostgres(t)
}

func (f *fixture) restorePostgres(t *testing.T) store.Config {
	t.Helper()
	dump, restore := pgTool(t, "pg_dump"), pgTool(t, "pg_restore")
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

	// The documented procedure: a custom-format dump, restored with pg_restore
	// into an empty database. Dump and restore go through stdout and stdin.
	var size int64
	if err := f.stores.DB.QueryRow(`SELECT COALESCE(SUM(pg_total_relation_size(c.oid)), 0) FROM pg_class c
		WHERE c.relnamespace = current_schema()::regnamespace AND c.relkind = 'r'`).Scan(&size); err != nil {
		t.Fatalf("database size: %v", err)
	}
	archive := filepath.Join(t.TempDir(), "backup.dump")
	out, err := os.OpenFile(archive, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) // #nosec G304 -- test temp file
	if err != nil {
		t.Fatal(err)
	}
	var stderr bytes.Buffer
	cmd := exec.Command(dump, "--format=custom", "--dbname", plain.String(), "--schema", schema) // #nosec G204 -- test tool path
	cmd.Stdout, cmd.Stderr = out, &stderr
	started := time.Now()
	err = cmd.Run()
	took := time.Since(started)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("pg_dump: %v\n%s", err, stderr.String())
	}
	t.Logf("backup (pg_dump): %s; tables %s, dump %s", took, mebibytes(size), fileSize(t, archive))

	database := schema + "_restored"
	admin, err := sql.Open("pgx", plain.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	if _, err := admin.Exec(`CREATE DATABASE ` + database); err != nil {
		t.Fatalf("create empty database: %v", err)
	}
	t.Cleanup(func() {
		if _, err := admin.Exec(`DROP DATABASE ` + database + ` WITH (FORCE)`); err != nil {
			t.Errorf("drop restored database: %v", err)
		}
	})
	target := plain
	target.Path = "/" + database
	in, err := os.Open(archive) // #nosec G304 -- test temp file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	cmd = exec.Command(restore, "--dbname", target.String(), "--no-owner", "--no-privileges", "--exit-on-error") // #nosec G204 -- test tool path
	cmd.Stdin = in
	started = time.Now()
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("pg_restore: %v\n%s", err, out)
	}
	t.Logf("restore (pg_restore, one job): %s", time.Since(started))
	query.Set("search_path", schema)
	target.RawQuery = query.Encode()
	cfg := f.cfg
	cfg.PostgresURL = target.String()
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

func copyPrivateFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from) // #nosec G304 -- test temp file
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = in.Close() }()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600) // #nosec G304 -- test temp file
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		t.Fatalf("copy backup: %v", err)
	}
}

func fileSize(t *testing.T, path string) string {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return mebibytes(info.Size())
}

func mebibytes(n int64) string { return fmt.Sprintf("%d MiB", n>>20) }

type restoreRows struct{ Hosts, Operations, Targets, Packages, Audit int }

func restoreRowCounts(t *testing.T, db *sql.DB) restoreRows {
	t.Helper()
	var rows restoreRows
	err := db.QueryRow(`SELECT (SELECT COUNT(*) FROM managed_hosts), (SELECT COUNT(*) FROM operations),
		(SELECT COUNT(*) FROM operation_targets), (SELECT COUNT(*) FROM managed_host_packages),
		(SELECT COUNT(*) FROM audit_events)`).Scan(&rows.Hosts, &rows.Operations, &rows.Targets, &rows.Packages, &rows.Audit)
	if err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return rows
}

func restoreScaleHosts(t *testing.T) int {
	t.Helper()
	value := os.Getenv("MACHINARCHY_RESTORE_HOSTS")
	if value == "" {
		return 0
	}
	hosts, err := strconv.Atoi(value)
	if err != nil || hosts < 1 || hosts > 10_000 {
		t.Fatalf("MACHINARCHY_RESTORE_HOSTS = %q; want 1 to 10000", value)
	}
	return hosts
}

// The assumed history behind each host: about a year of daily use. Run output is
// random text, as incompressible as the ciphertext the server stores.
const (
	scaleOperations    = 7300 // 20 a day for 365 days, whatever the fleet size
	scaleTargets       = 50   // per Operation (at most the fleet size)
	scaleOutputBytes   = 4 << 10
	scaleAuditPerHost  = 400
	scalePackages      = 750 // per host
	scaleRowsPerCommit = 1000
)

// seedRestoreScale writes the large dataset: hosts through the repository,
// audit events through the store (so the chain is valid), and run history and
// package inventories with plain inserts in large transactions.
func (f *fixture) seedRestoreScale(t *testing.T, hosts int) {
	t.Helper()
	ctx := context.Background()
	started := time.Now()
	now := started.UTC()
	stamp := now.Format(time.RFC3339Nano)

	ids := make([]string, hosts)
	for i := range ids {
		host, err := resource.NewHost(1, 0, fmt.Sprintf("scale-%05d", i), map[string]string{"tier": "web"}, resource.HostSpec{}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		ids[i] = string(host.Metadata.ID)
	}

	batch := &restoreBatch{t: t, f: f}
	appender, ok := f.stores.Audit.(interface {
		AppendAudit(context.Context, *sql.Tx, domain.AuditEvent) error
	})
	if !ok {
		t.Fatal("audit store cannot append")
	}
	for i := range hosts * scaleAuditPerHost {
		if err := appender.AppendAudit(ctx, batch.next(), domain.AuditEvent{WorkspaceID: 1,
			Action: "host.update", TargetType: "host", TargetID: ids[i%hosts],
			Details: map[string]string{"name": "scale"}}); err != nil {
			t.Fatal(err)
		}
	}

	random := make([]byte, scaleOutputBytes*3/4)
	targets := min(scaleTargets, hosts)
	for i := range scaleOperations {
		operation := fmt.Sprintf("scale-op-%06d", i)
		batch.exec(`INSERT INTO operations (id, workspace_id, task_name, state, revision, spec_encrypted, created_at, finished_at)
			VALUES ($1, 1, 'exec.run', $2, 1, $3, $4, $4)`, operation, "Succeeded", "scale-spec", stamp)
		for j := range targets {
			if _, err := rand.Read(random); err != nil {
				t.Fatal(err)
			}
			batch.exec(`INSERT INTO operation_targets (operation_id, host_id, host_generation, display_name, state, exit_code, output)
				VALUES ($1, $2, 1, 'scale', $3, 0, $4)`,
				operation, ids[(i+j)%hosts], "Succeeded", base64.StdEncoding.EncodeToString(random))
		}
	}

	for _, id := range ids {
		batch.exec(`INSERT INTO managed_host_inventories (host_id, workspace_id, collected_at_ns, manager, truncated)
			VALUES ($1, 1, $2, 'dpkg', 0)`, id, now.UnixNano())
		for j := range scalePackages {
			batch.exec(`INSERT INTO managed_host_packages (host_id, name, version, architecture)
				VALUES ($1, $2, '1.2.3-1', 'amd64')`, id, fmt.Sprintf("package-%04d", j))
		}
	}
	batch.commit()
	for {
		claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, "seed", now.Add(time.Second), time.Minute, 100)
		if err != nil {
			t.Fatal(err)
		}
		if len(claimed) == 0 {
			break
		}
		for _, event := range claimed {
			if err := f.stores.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, "seed", event.Envelope.ID, now.Add(2*time.Second)); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Logf("seeded %d hosts, %d operations of %d targets, %d audit events, %d packages in %s",
		hosts, scaleOperations, targets, hosts*scaleAuditPerHost, hosts*scalePackages, time.Since(started))
}

// restoreBatch groups inserts into transactions. $n placeholders work on both
// engines.
type restoreBatch struct {
	t    *testing.T
	f    *fixture
	tx   *sql.Tx
	rows int
}

func (b *restoreBatch) next() *sql.Tx {
	b.t.Helper()
	if b.rows >= scaleRowsPerCommit {
		b.commit()
	}
	if b.tx == nil {
		tx, err := b.f.stores.DB.Begin()
		if err != nil {
			b.t.Fatal(err)
		}
		b.tx = tx
	}
	b.rows++
	return b.tx
}

func (b *restoreBatch) exec(query string, args ...any) {
	b.t.Helper()
	if _, err := b.next().Exec(query, args...); err != nil {
		b.t.Fatalf("seed: %v", err)
	}
}

func (b *restoreBatch) commit() {
	b.t.Helper()
	if b.tx == nil {
		return
	}
	if err := b.tx.Commit(); err != nil {
		b.t.Fatal(err)
	}
	b.tx, b.rows = nil, 0
}
