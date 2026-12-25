package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store"
)

func (f *fixture) addLoginEntry(t *testing.T, subject string, started, blockedUntil time.Time) {
	t.Helper()
	if _, err := f.stores.DB.Exec(f.pick(`INSERT INTO login_failures (scope, subject, failures, window_started_at_ns, blocked_until_ns) VALUES ('account', ?, 3, ?, ?)`,
		`INSERT INTO login_failures (scope, subject, failures, window_started_at_ns, blocked_until_ns) VALUES ('account', $1, 3, $2, $3)`),
		subject, started.UnixNano(), blockedUntil.UnixNano()); err != nil {
		t.Fatal(err)
	}
}

func (f *fixture) hasLoginEntry(t *testing.T, subject string) bool {
	t.Helper()
	var n int
	if err := f.stores.DB.QueryRow(f.pick(`SELECT COUNT(*) FROM login_failures WHERE subject = ?`,
		`SELECT COUNT(*) FROM login_failures WHERE subject = $1`), subject).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n == 1
}

// testLoginFailuresAtOnceAreAllCounted: two failures from one network on two
// accounts, one of which has an old entry, once ended in a deadlock, and the
// one PostgreSQL gave up was not counted (145.26).
func testLoginFailuresAtOnceAreAllCounted(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite writes one transaction at a time")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	policy := domain.DefaultLoginThrottlePolicy()
	now := time.Now()
	const network = "192.0.2.10"
	f.addLoginEntry(t, "name:old", now.Add(-72*time.Hour), now.Add(-72*time.Hour))
	fail := func(account string) chan error {
		done := make(chan error, 1)
		go func() {
			_, err := f.stores.LoginThrottle.RecordLoginFailure(ctx, domain.LoginFailure{Account: account, Network: network}, policy, now)
			done <- err
		}()
		return done
	}
	hold, err := f.raw(t).BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback() }()
	// The failure on the old entry stops here: its account row is taken, the
	// row of the network is not.
	if _, err := hold.ExecContext(ctx, `INSERT INTO login_failures (scope, subject, failures, window_started_at_ns) VALUES ('account', $1, 1, 0)`,
		"from:"+network+"|name:old"); err != nil {
		t.Fatal(err)
	}
	waiting := func() (n int) {
		t.Helper()
		if err := f.stores.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM pg_stat_activity
			WHERE cardinality(pg_blocking_pids(pid)) > 0 AND datname = current_database() AND query LIKE '%login_failures%'`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	old := fail("name:old")
	for waiting() < 1 {
		time.Sleep(5 * time.Millisecond)
	}
	other := fail("name:other")
	var otherErr error
	for finished := false; !finished && waiting() < 2; {
		select {
		case otherErr = <-other:
			finished = true
			other <- otherErr
		case <-time.After(5 * time.Millisecond):
		}
	}
	if err := hold.Rollback(); err != nil {
		t.Fatal(err)
	}
	for name, done := range map[string]chan error{"the old account": old, "the other account": other} {
		if err := <-done; err != nil {
			t.Errorf("failure on %s was not counted: %v", name, err)
		}
	}
	var failures int
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT failures FROM login_failures WHERE scope = 'network' AND subject = $1`, network).Scan(&failures); err != nil || failures != 2 {
		t.Errorf("failures of the network = %d, %v; want 2", failures, err)
	}
}

// testLoginFailurePrune: old entries go in parts, by the job and not by a
// sign-in; whatever can still hold somebody back stays.
func testLoginFailurePrune(t *testing.T, f *fixture) {
	ctx := context.Background()
	pruner, ok := f.stores.LoginThrottle.(domain.LoginFailurePruner)
	if !ok {
		t.Fatal("the store does not implement LoginFailurePruner")
	}
	now := time.Now()
	cutoff := now.Add(-domain.MaxLoginFailureWindow)
	old := cutoff.Add(-time.Second)
	gone := []string{"name:old-1", "name:old-2", "name:old-3"}
	for _, subject := range gone {
		f.addLoginEntry(t, subject, old, old)
	}
	f.addLoginEntry(t, "name:in-window", cutoff.Add(time.Minute), old)
	f.addLoginEntry(t, "name:blocked", old, now.Add(time.Minute))

	if _, err := f.stores.LoginThrottle.RecordLoginFailure(ctx, domain.LoginFailure{Account: "name:new", Network: "192.0.2.1"},
		domain.DefaultLoginThrottlePolicy(), now); err != nil {
		t.Fatal(err)
	}
	for _, subject := range gone {
		if !f.hasLoginEntry(t, subject) {
			t.Errorf("a failed sign-in deleted %s of another account", subject)
		}
	}
	if _, err := pruner.PruneLoginFailures(ctx, now, 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("prune without a limit = %v, want ErrInvalidInput", err)
	}

	if f.engine == store.EnginePostgres {
		// A sign-in holds an old entry: the job passes it and waits for nothing.
		limited, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		hold, err := f.raw(t).BeginTx(limited, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = hold.Rollback() }()
		if _, err := hold.ExecContext(limited, `UPDATE login_failures SET failures = 1, window_started_at_ns = $1 WHERE subject = 'name:old-1'`, now.UnixNano()); err != nil {
			t.Fatal(err)
		}
		if n, err := pruner.PruneLoginFailures(limited, now, 10); err != nil || n != 2 {
			t.Fatalf("prune beside a sign-in = %d, %v; want the other 2", n, err)
		}
		if err := hold.Rollback(); err != nil {
			t.Fatal(err)
		}
	} else if n, err := pruner.PruneLoginFailures(ctx, now, 2); err != nil || n != 2 {
		t.Fatalf("first part = %d, %v; want 2", n, err)
	}
	if n, err := pruner.PruneLoginFailures(ctx, now, 2); err != nil || n != 1 {
		t.Fatalf("last part = %d, %v; want 1", n, err)
	}
	for _, subject := range []string{"name:in-window", "name:blocked", "name:new"} {
		if !f.hasLoginEntry(t, subject) {
			t.Errorf("the job deleted %s, which still counts", subject)
		}
	}
}
