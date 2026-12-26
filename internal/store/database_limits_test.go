package store_test

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
)

// limited opens a PostgreSQL store with the given limits.
func limited(t *testing.T, url string, limits store.Config) *store.Stores {
	t.Helper()
	limits.Engine, limits.PostgresURL, limits.EncryptionSecret = store.EnginePostgres, url, "database-limits-secret-long-enough"
	limits.MaxOpenConns, limits.MaxIdleConns = 4, 4
	stores, err := store.Open(t.Context(), limits)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return stores
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// holdTables locks tables in a session of its own until release is called.
func holdTables(t *testing.T, url, tables string) (release func()) {
	t.Helper()
	db, err := sql.Open("pgx", url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	tx, err := db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.ExecContext(t.Context(), `LOCK TABLE `+tables+` IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	return func() { _ = tx.Rollback() }
}

// Whoever waits for a lock gives up long before the statement limit, so that
// one stuck writer does not take every connection of the pool (145.30).
func TestPostgresLockWaitEnds(t *testing.T) {
	url := pgtest.URL(t)
	stores := limited(t, url, store.Config{StatementTimeout: 20 * time.Second, LockTimeout: 300 * time.Millisecond})
	defer holdTables(t, url, "users")()
	began := time.Now()
	var n int
	err := stores.DB.QueryRowContext(t.Context(), `SELECT count(*) FROM users`).Scan(&n)
	if sqlState(err) != "55P03" {
		t.Fatalf("a wait for a lock = %v, want SQLSTATE 55P03", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("the wait lasted %s", took)
	}
}

// A transaction that its program forgot loses its connection, and with it the
// locks that others wait for.
func TestPostgresForgottenTransactionEnds(t *testing.T) {
	stores := limited(t, pgtest.URL(t), store.Config{IdleTransactionTimeout: 300 * time.Millisecond})
	tx, err := stores.DB.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), `LOCK TABLE users IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	var n int
	if err := stores.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		t.Fatalf("the forgotten transaction still holds its lock: %v", err)
	}
	if _, err := tx.ExecContext(t.Context(), `SELECT 1`); sqlState(err) != "25P03" && !errors.Is(err, domain.ErrDatabaseConnectionLost) {
		t.Fatalf("the next statement of the forgotten transaction = %v, want SQLSTATE 25P03 or a lost connection", err)
	}
	// The pool drops the connection and goes on.
	_ = tx.Rollback()
	for range 6 {
		if err := stores.DB.QueryRowContext(t.Context(), `SELECT 1`).Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
}

func TestPostgresUnusedConnectionsClose(t *testing.T) {
	stores := limited(t, pgtest.URL(t), store.Config{ConnMaxIdleTime: 200 * time.Millisecond})
	var used []*sql.Conn
	for range 4 {
		conn, err := stores.DB.Conn(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		used = append(used, conn)
	}
	for _, conn := range used {
		_ = conn.Close()
	}
	for deadline := time.Now().Add(10 * time.Second); stores.DB.Stats().OpenConnections > 0; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d unused connections are still open", stores.DB.Stats().OpenConnections)
		}
	}
}

// A value in the URL is the operator's own choice.
func TestPostgresLimitsInTheURLComeFirst(t *testing.T) {
	url := pgtest.URL(t) + "&lock_timeout=1234ms&idle_in_transaction_session_timeout=2345ms"
	stores := limited(t, url, store.Config{LockTimeout: time.Second, IdleTransactionTimeout: time.Second})
	for setting, want := range map[string]string{"lock_timeout": "1234ms", "idle_in_transaction_session_timeout": "2345ms"} {
		var got string
		if err := stores.DB.QueryRowContext(t.Context(), `SHOW `+setting).Scan(&got); err != nil || got != want {
			t.Errorf("%s = %q, %v; want %s", setting, got, err, want)
		}
	}
}

// Every clean-up works on under a limit of its own: on a large database one of
// its statements can take longer than any request may, and it would fail at the
// same place each time. A lock that is held for longer than the limit of a
// request stands in for the large database.
func TestPostgresCleanUpOutlastsTheRequestLimit(t *testing.T) {
	const requestLimit = 200 * time.Millisecond
	url := pgtest.URL(t)
	stores := limited(t, url, store.Config{StatementTimeout: requestLimit})
	old := time.Now().Add(-400 * 24 * time.Hour)
	cleanups := map[string]func(context.Context) error{
		"sessions": func(ctx context.Context) error {
			_, err := stores.Sessions.(domain.SessionPruner).PruneSessions(ctx, old, 10)
			return err
		},
		"failed logins": func(ctx context.Context) error {
			_, err := stores.LoginThrottle.(domain.LoginFailurePruner).PruneLoginFailures(ctx, old, 10)
			return err
		},
		"audit events": func(ctx context.Context) error {
			_, err := stores.Audit.(domain.PrunedAuditRemover).RemovePrunedAuditEvents(ctx, 10)
			return err
		},
		"run output": func(ctx context.Context) error {
			_, err := stores.Operations.ExpireOperationOutput(ctx, old, 10)
			return err
		},
		"fact history": func(ctx context.Context) error {
			_, err := stores.Operations.PruneHostFactsHistory(ctx, old, 10)
			return err
		},
		"outbox": func(ctx context.Context) error {
			_, err := stores.Outbox.Prune(ctx, old, 10)
			return err
		},
	}
	for _, kind := range []resource.WorkKind{resource.WorkWorkflowRuns, resource.WorkPlans, resource.WorkPlanHistory, resource.WorkQuietChecks, resource.WorkRuns} {
		cleanups["work "+string(kind)] = func(ctx context.Context) error {
			_, err := stores.ResourceHosts.(resource.WorkDeleter).DeleteFinishedWork(ctx, kind, old, resource.WorkCursor{}, 10)
			return err
		}
	}
	const tables = `user_sessions, login_failures, audit_checkpoints, operations, managed_host_fact_history, outbox_deliveries,
		workflow_runs, config_plans, config_reconciliations, config_plan_history`
	for name, clean := range cleanups {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			release := holdTables(t, url, tables)
			time.AfterFunc(3*requestLimit, release)
			if err := clean(t.Context()); err != nil {
				t.Fatalf("clean-up behind a lock of %s: %v", 3*requestLimit, err)
			}
		})
	}
	// What a request asks on the same connections keeps its limit.
	for range 4 {
		var limit string
		if err := stores.DB.QueryRowContext(t.Context(), `SHOW statement_timeout`).Scan(&limit); err != nil || limit != "200ms" {
			t.Fatalf("statement_timeout after the clean-ups = %q, %v", limit, err)
		}
	}
}
