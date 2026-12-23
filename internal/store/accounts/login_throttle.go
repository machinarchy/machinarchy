package accounts

import (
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
// atomic upsert, so concurrent failures are never lost.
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
			Details: map[string]string{"network": failure.Network, "reason": "invalid_credentials"}}); err != nil {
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
	// Forget long-finished entries.
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM login_failures WHERE window_started_at_ns < ? AND blocked_until_ns < ?`),
		now.Add(-2*policy.Window).UnixNano(), now.UnixNano()); err != nil {
		return 0, fmt.Errorf("prune login failures: %w", err)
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
