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

// replaceLastSignIn makes session the account's last sign-in, with no failed
// try since, and returns the one before it, or nil.
func (s *Store) replaceLastSignIn(ctx context.Context, tx *sql.Tx, session domain.Session) (*domain.PreviousSignIn, error) {
	query := `SELECT signed_in_at_ns, client, client_ip, failed_tries FROM last_sign_ins WHERE user_id = ?`
	if s.dialect == sqldialect.PostgreSQL {
		// A try that fails now is counted before or after, never lost. SQLite has
		// one writer.
		query += ` FOR UPDATE`
	}
	previous := &domain.PreviousSignIn{}
	var at int64
	err := tx.QueryRowContext(ctx, s.bind(query), session.UserID).Scan(&at, &previous.Client, &previous.ClientIP, &previous.FailedTries)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		previous = nil
	case err != nil:
		return nil, fmt.Errorf("read last sign-in: %w", err)
	default:
		previous.At = time.Unix(0, at).UTC()
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO last_sign_ins (user_id, signed_in_at_ns, client, client_ip, failed_tries) VALUES (?, ?, ?, ?, 0)
		ON CONFLICT (user_id) DO UPDATE SET signed_in_at_ns = excluded.signed_in_at_ns, client = excluded.client,
			client_ip = excluded.client_ip, failed_tries = 0`),
		session.UserID, session.CreatedAt.UnixNano(), domain.ClientName(session.UserAgent), truncate(session.ClientIP, 64)); err != nil {
		return nil, fmt.Errorf("record last sign-in: %w", err)
	}
	return previous, nil
}

// countFailedSignIn counts a try that failed. An unknown account (userID 0) and
// one that never signed in have no row; the statement runs all the same, so that
// both take as long.
func (s *Store) countFailedSignIn(ctx context.Context, tx *sql.Tx, userID int) error {
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE last_sign_ins SET failed_tries = failed_tries + 1 WHERE user_id = ?`), userID); err != nil {
		return fmt.Errorf("count failed sign-in: %w", err)
	}
	return nil
}

// dropLastSignIn forgets it with the membership: the account row stays, its
// address must not.
func (s *Store) dropLastSignIn(ctx context.Context, tx *sql.Tx, userID int) error {
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM last_sign_ins WHERE user_id = ?`), userID); err != nil {
		return fmt.Errorf("delete last sign-in: %w", err)
	}
	return nil
}
