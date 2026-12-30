package accounts

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.LoginThrottleStore = (*Store)(nil)

// pairSubject keys the failures of one network on one account. It is stored
// under scope 'account' and cannot collide with an account's own subject,
// which starts with "user:" or "name:". The network comes first, so that
// truncation never cuts it off.
func pairSubject(account, network string) string {
	return truncate("from:"+network+"|"+account, 256)
}

// pendingSubject keys the attempts on subject that are being checked now. They
// are rows beside the failures, under the same scope; the prefix comes first,
// so it collides with no other subject.
func pendingSubject(subject string) string {
	return truncate("pending:"+subject, 256)
}

// pendingLease is the longest an admitted attempt that was never released (its
// process died) still counts, whatever is admitted after it. A pending row holds
// two generations of half a lease each: the current one in failures, the one
// before it in blocked_until_ns, and the current one's start in
// window_started_at_ns. So an attempt counts for at least half a lease, and its
// release takes it from the generation its time of admission falls in.
const pendingLease = time.Minute

// admission is one limit an attempt is held against.
type admission struct {
	scope, subject string
	limit          int
}

// admissions lists the limits of an attempt, always in the same order, so that
// attempts at once lock their rows without deadlock. A limit of 0 is not
// checked, only counted.
func admissions(account, network string, policy domain.LoginThrottlePolicy) []admission {
	list := []admission{
		{"account", pairSubject(account, network), policy.FreeFailures},
		{"account", truncate(account, 256), policy.AccountMaxFailures},
	}
	if network != "" {
		list = append(list, admission{"network", truncate(network, 256), policy.IPMaxFailures})
	}
	return list
}

// AdmitLogin implements domain.LoginThrottleStore. Counting the attempt comes
// first: it locks the row, so attempts at once are decided one after another.
func (s *Store) AdmitLogin(ctx context.Context, account, network string, policy domain.LoginThrottlePolicy, now time.Time) (time.Time, error) {
	if account == "" {
		return time.Time{}, fmt.Errorf("%w: a login attempt needs an account", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return time.Time{}, fmt.Errorf("begin login attempt: %w", err)
	}
	// A refused attempt rolls back: it counts nowhere.
	defer sqldialect.Rollback(tx, s.logger, "admit login attempt")
	var until time.Time
	for _, limit := range admissions(account, network, policy) {
		pending, err := s.countPending(ctx, tx, limit.scope, limit.subject, now)
		if err != nil {
			return time.Time{}, err
		}
		var failures int
		var blocked int64
		err = tx.QueryRowContext(ctx, s.bind(`SELECT CASE WHEN window_started_at_ns < ? THEN 0 ELSE failures END, blocked_until_ns
			FROM login_failures WHERE scope = ? AND subject = ?`),
			now.Add(-policy.Window).UnixNano(), limit.scope, limit.subject).Scan(&failures, &blocked)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return time.Time{}, fmt.Errorf("read login throttle: %w", err)
		}
		if blocked > now.UnixNano() && time.Unix(0, blocked).After(until) {
			until = time.Unix(0, blocked).UTC()
		}
		// An attempt alone is let through once the delay is over, whatever
		// failed before; only company is held to the limit.
		if pending > 1 && failures+pending > limit.limit && until.IsZero() {
			until = now.Add(policy.BaseDelay)
		}
	}
	if !until.IsZero() {
		return until, nil
	}
	if err := tx.Commit(); err != nil {
		return time.Time{}, fmt.Errorf("commit login attempt: %w", err)
	}
	return time.Time{}, nil
}

// countPending adds one attempt to subject's attempts in progress and returns
// how many there are, this one included. It writes one row, which also makes
// attempts at once wait for each other.
func (s *Store) countPending(ctx context.Context, tx *sql.Tx, scope, subject string, now time.Time) (int, error) {
	var pending int
	half := pendingLease / 2
	turned, gone := now.Add(-half).UnixNano(), now.Add(-pendingLease).UnixNano()
	err := tx.QueryRowContext(ctx, s.bind(`INSERT INTO login_failures (scope, subject, failures, window_started_at_ns, blocked_until_ns)
		VALUES (?, ?, 1, ?, 0)
		ON CONFLICT (scope, subject) DO UPDATE SET
			failures = CASE WHEN login_failures.window_started_at_ns <= ? THEN 1 ELSE login_failures.failures + 1 END,
			blocked_until_ns = CASE WHEN login_failures.window_started_at_ns <= ? THEN 0
				WHEN login_failures.window_started_at_ns <= ? THEN login_failures.failures
				ELSE login_failures.blocked_until_ns END,
			window_started_at_ns = CASE WHEN login_failures.window_started_at_ns <= ? THEN excluded.window_started_at_ns
				WHEN login_failures.window_started_at_ns <= ? THEN login_failures.window_started_at_ns + ?
				ELSE login_failures.window_started_at_ns END
		RETURNING failures + blocked_until_ns`), scope, pendingSubject(subject), now.UnixNano(),
		turned, gone, turned, gone, turned, half.Nanoseconds()).Scan(&pending)
	if err != nil {
		return 0, fmt.Errorf("count login attempt: %w", err)
	}
	return pending, nil
}

// ReleaseLogin implements domain.LoginThrottleStore.
func (s *Store) ReleaseLogin(ctx context.Context, account, network string, admittedAt time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin login release: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "release login attempt")
	// The limits are not needed to release: only the rows. The attempt is in the
	// current generation, in the one before, or no longer counted.
	at, half := admittedAt.UnixNano(), (pendingLease / 2).Nanoseconds()
	for _, limit := range admissions(account, network, domain.LoginThrottlePolicy{}) {
		subject := pendingSubject(limit.subject)
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE login_failures SET
			failures = CASE WHEN window_started_at_ns <= ? AND failures > 0 THEN failures - 1 ELSE failures END,
			blocked_until_ns = CASE WHEN window_started_at_ns > ? AND window_started_at_ns - ? <= ? AND blocked_until_ns > 0
				THEN blocked_until_ns - 1 ELSE blocked_until_ns END
			WHERE scope = ? AND subject = ?`),
			at, at, half, at, limit.scope, subject); err != nil {
			return fmt.Errorf("release login attempt: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM login_failures WHERE scope = ? AND subject = ? AND failures <= 0 AND blocked_until_ns <= 0`),
			limit.scope, subject); err != nil {
			return fmt.Errorf("release login attempt: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit login release: %w", err)
	}
	return nil
}

// LoginBlockedUntil implements domain.LoginThrottleStore.
func (s *Store) LoginBlockedUntil(ctx context.Context, account, network string, now time.Time) (time.Time, error) {
	var until sql.NullInt64
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT MAX(blocked_until_ns) FROM login_failures
		WHERE (scope = 'account' AND subject IN (?, ?)) OR (scope = 'network' AND subject = ?)`),
		truncate(account, 256), pairSubject(account, network), truncate(network, 256)).Scan(&until)
	if err != nil {
		return time.Time{}, fmt.Errorf("read login throttle: %w", err)
	}
	if !until.Valid || until.Int64 <= now.UnixNano() {
		return time.Time{}, nil
	}
	return time.Unix(0, until.Int64).UTC(), nil
}

// RecordLoginFailure implements domain.LoginThrottleStore. Each count is one
// atomic upsert, so concurrent failures are never lost. It writes only its own
// rows, always the account, its audit chain, the network on the account, the
// network, then the account's last sign-in, so that failures at once wait for
// each other without deadlock.
// Old rows are deleted by a job (PruneLoginFailures).
func (s *Store) RecordLoginFailure(ctx context.Context, failure domain.LoginFailure, policy domain.LoginThrottlePolicy, now time.Time) (int, error) {
	if failure.Account == "" {
		return 0, fmt.Errorf("%w: a login failure needs an account", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin login failure: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "record login failure")
	windowStart := now.Add(-policy.Window).UnixNano()

	accountFailures, accountStarted, err := s.countFailure(ctx, tx, "account", failure.Account, now, windowStart)
	if err != nil {
		return 0, err
	}
	// Audit the first failure of a real account per window: bounded to one
	// event per account per window, whatever the attacker sends.
	if accountFailures == 1 && failure.WorkspaceID > 0 {
		if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: failure.WorkspaceID, Action: domain.AuditLoginFailed,
			TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(failure.UserID), Outcome: domain.AuditOutcomeDenied,
			Details: map[string]string{"network": failure.Network, "reason": cmp.Or(failure.Reason, domain.LoginFailedCredentials)}}); err != nil {
			return 0, err
		}
	}
	if err := s.delayNetwork(ctx, tx, failure, policy, now, windowStart); err != nil {
		return 0, err
	}
	if err := s.holdAccount(ctx, tx, failure, policy, now, accountFailures, accountStarted); err != nil {
		return 0, err
	}
	if failure.Network != "" {
		networkFailures, started, err := s.countFailure(ctx, tx, "network", failure.Network, now, windowStart)
		if err != nil {
			return 0, err
		}
		if networkFailures >= policy.IPMaxFailures {
			if err := s.block(ctx, tx, "network", failure.Network, time.Unix(0, started).Add(policy.Window)); err != nil {
				return 0, err
			}
		}
	}
	if failure.SignIn {
		if err := s.countFailedSignIn(ctx, tx, failure.UserID); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit login failure: %w", err)
	}
	return accountFailures, nil
}

// delayNetwork counts the failure for the network on the account and, past
// the free failures, makes that network wait.
func (s *Store) delayNetwork(ctx context.Context, tx *sql.Tx, failure domain.LoginFailure, policy domain.LoginThrottlePolicy, now time.Time, windowStart int64) error {
	pair := pairSubject(failure.Account, failure.Network)
	failures, _, err := s.countFailure(ctx, tx, "account", pair, now, windowStart)
	if err != nil {
		return err
	}
	delay := policy.AccountDelay(failures)
	if delay == 0 {
		return nil
	}
	if err := s.block(ctx, tx, "account", pair, now.Add(delay)); err != nil {
		return err
	}
	// Audit the start of a network's backoff once per window.
	if failures != policy.FreeFailures+1 {
		return nil
	}
	return s.auditThrottled(ctx, tx, failure, "network", failures, delay)
}

// holdAccount is the backstop over all networks: past the account's limit
// nothing more is tried until the window that started at started ends.
func (s *Store) holdAccount(ctx context.Context, tx *sql.Tx, failure domain.LoginFailure, policy domain.LoginThrottlePolicy, now time.Time, failures int, started int64) error {
	if failures < policy.AccountMaxFailures {
		return nil
	}
	until := time.Unix(0, started).Add(policy.Window)
	if err := s.block(ctx, tx, "account", failure.Account, until); err != nil {
		return err
	}
	if failures != policy.AccountMaxFailures {
		return nil
	}
	return s.auditThrottled(ctx, tx, failure, "account", failures, until.Sub(now))
}

// auditThrottled records the start of a backoff, for real accounts. limit says
// which one: "network" (this network on this account) or "account" (the
// account over all networks).
func (s *Store) auditThrottled(ctx context.Context, tx *sql.Tx, failure domain.LoginFailure, limit string, failures int, delay time.Duration) error {
	if failure.WorkspaceID <= 0 {
		return nil
	}
	return s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: failure.WorkspaceID, Action: domain.AuditLoginThrottled,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(failure.UserID), Outcome: domain.AuditOutcomeDenied,
		Details: map[string]string{"failures": fmt.Sprint(failures), "limit": limit, "network": failure.Network,
			"retry_after": delay.String()}})
}

// countFailure adds one failure to scope/subject, starting a new window when
// the last one ended, and returns the count and the window's start.
func (s *Store) countFailure(ctx context.Context, tx *sql.Tx, scope, subject string, now time.Time, windowStart int64) (int, int64, error) {
	var failures int
	var started int64
	err := tx.QueryRowContext(ctx, s.bind(`INSERT INTO login_failures (scope, subject, failures, window_started_at_ns, blocked_until_ns)
		VALUES (?, ?, 1, ?, 0)
		ON CONFLICT (scope, subject) DO UPDATE SET
			failures = CASE WHEN login_failures.window_started_at_ns < ? THEN 1 ELSE login_failures.failures + 1 END,
			window_started_at_ns = CASE WHEN login_failures.window_started_at_ns < ? THEN excluded.window_started_at_ns ELSE login_failures.window_started_at_ns END
		RETURNING failures, window_started_at_ns`), scope, truncate(subject, 256), now.UnixNano(), windowStart, windowStart).Scan(&failures, &started)
	if err != nil {
		return 0, 0, fmt.Errorf("count login failure: %w", err)
	}
	return failures, started, nil
}

func (s *Store) block(ctx context.Context, tx *sql.Tx, scope, subject string, until time.Time) error {
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE login_failures SET blocked_until_ns = ? WHERE scope = ? AND subject = ?`),
		until.UnixNano(), scope, truncate(subject, 256)); err != nil {
		return fmt.Errorf("block login: %w", err)
	}
	return nil
}

// ResetLoginFailures implements domain.LoginThrottleStore.
func (s *Store) ResetLoginFailures(ctx context.Context, account, network string) error {
	if _, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM login_failures WHERE scope = 'account' AND subject = ?`),
		pairSubject(account, network)); err != nil &&
		!errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reset login failures: %w", err)
	}
	return nil
}
