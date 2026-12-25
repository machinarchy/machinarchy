package store_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
)

// A migration that cannot lock a table gives up, because every request for
// that table queues behind it. It leaves nothing behind, and the next start
// goes on.
func TestPostgresMigrationGivesUpOnALockedTable(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := sql.Open("pgx", pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := store.MigrateUpTo(ctx, db, store.EnginePostgres, 52); err != nil {
		t.Fatal(err)
	}

	holder, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	// Migration 53 changes config_reconciliations first and creates an index
	// on workflow_runs near its end, so work is undone here.
	if _, err := holder.ExecContext(ctx, `LOCK TABLE workflow_runs IN ROW EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}

	blocked, cancelBlocked := context.WithTimeout(ctx, 20*time.Second)
	defer cancelBlocked()
	err = store.MigrateWithLockWait(blocked, db, store.EnginePostgres, 300*time.Millisecond)
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("migrate while a transaction holds the table = %v, want SQLSTATE 55P03", err)
	}
	for _, want := range []string{"migration 53", "300ms", "stop every other server", "start again"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the error does not say %q: %v", want, err)
		}
	}
	var latest, columns int
	if err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest != 52 {
		t.Fatalf("schema version after giving up = %d, %v; want 52", latest, err)
	}
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'config_reconciliations' AND column_name = 'finding'`).Scan(&columns); err != nil || columns != 0 {
		t.Fatalf("columns left by the failed migration = %d, %v", columns, err)
	}

	if err := holder.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateWithLockWait(ctx, db, store.EnginePostgres, 300*time.Millisecond); err != nil {
		t.Fatalf("the next start: %v", err)
	}
	if err := db.QueryRowContext(ctx, `SELECT max(version) FROM schema_migrations`).Scan(&latest); err != nil || latest <= 52 {
		t.Fatalf("schema version after the next start = %d, %v", latest, err)
	}
}

// The turn of another server is no lock of a table: that wait lasts as long
// as its migrations.
func TestPostgresMigrationsWaitLongerForAnotherServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	db, err := sql.Open("pgx", pgtest.URL(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	other, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = other.Close() }()
	const migrationLockKey int64 = 0x6d61636869_6d67
	if _, err := other.ExecContext(ctx, `SELECT pg_advisory_lock($1)`, migrationLockKey); err != nil {
		t.Fatal(err)
	}
	released := make(chan error, 1)
	go func() {
		time.Sleep(time.Second)
		_, err := other.ExecContext(ctx, `SELECT pg_advisory_unlock($1)`, migrationLockKey)
		released <- err
	}()
	err = store.MigrateWithLockWait(ctx, db, store.EnginePostgres, 100*time.Millisecond)
	if unlockErr := <-released; unlockErr != nil {
		t.Fatal(unlockErr)
	}
	if err != nil {
		t.Fatalf("migrate after another server: %v", err)
	}
}
