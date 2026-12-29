package sqlite

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestPragmasSurviveReconnect (AUDIT Q-10): foreign keys and the busy timeout
// are connection settings. Set by Exec they hold only for the connection that
// ran it; every connection the pool opens later must have them too.
func TestPragmasSurviveReconnect(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := OpenDB(Config{DatabasePath: filepath.Join(dir, "p.db"), BusyTimeout: 7 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	if err := Configure(ctx, db); err != nil {
		t.Fatal(err)
	}
	// No idle connections: every query below runs on a newly opened one.
	db.SetMaxIdleConns(0)
	for i := range 3 {
		var foreignKeys, busyTimeout int
		if err := db.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&busyTimeout); err != nil {
			t.Fatal(err)
		}
		if foreignKeys != 1 || busyTimeout != 7000 {
			t.Fatalf("connection %d: foreign_keys=%d busy_timeout=%d, want 1 and 7000", i+1, foreignKeys, busyTimeout)
		}
	}
	if stats := db.Stats(); stats.OpenConnections > 1 {
		t.Errorf("open connections = %d", stats.OpenConnections)
	}
}

func TestOpenDBRefusesAQueryInThePath(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDB(Config{DatabasePath: filepath.Join(dir, "p.db?_pragma=foreign_keys(0)")}); err == nil {
		t.Fatal("a path with a query string was accepted")
	}
}

// TestTransactionsWaitForAnotherWriter: a second process, such as a command
// beside the server, may write to the same file. SQLite does not wait when a
// transaction that has already read wants to write, so the busy timeout holds
// only if the transaction takes the write lock when it begins.
func TestTransactionsWaitForAnotherWriter(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	open := func() *sql.DB {
		db, err := OpenDB(Config{DatabasePath: filepath.Join(dir, "p.db"), BusyTimeout: 30 * time.Second})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = db.Close() })
		if err := Configure(ctx, db); err != nil {
			t.Fatal(err)
		}
		return db
	}
	first, second := open(), open()
	if _, err := first.ExecContext(ctx, "CREATE TABLE t (n INTEGER)"); err != nil {
		t.Fatal(err)
	}

	holder, err := first.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	if _, err := holder.ExecContext(ctx, "INSERT INTO t VALUES (1)"); err != nil {
		t.Fatal(err)
	}

	// A read-only transaction does not wait for the writer.
	reader, err := second.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := reader.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count); err != nil || count != 0 {
		t.Fatalf("read beside the writer: %d rows, %v; want 0", count, err)
	}
	if err := reader.Rollback(); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- func() error {
			tx, err := second.BeginTx(ctx, nil)
			if err != nil {
				return err
			}
			defer func() { _ = tx.Rollback() }()
			var count int
			if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM t").Scan(&count); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, "INSERT INTO t VALUES (?)", count+1); err != nil {
				return err
			}
			return tx.Commit()
		}()
	}()
	select {
	case err := <-done:
		t.Fatalf("the second writer did not wait: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("second writer: %v", err)
	}
	// It read what the first one wrote.
	var highest int
	if err := first.QueryRowContext(ctx, "SELECT max(n) FROM t").Scan(&highest); err != nil || highest != 2 {
		t.Fatalf("highest = %d, %v; want 2", highest, err)
	}
}
