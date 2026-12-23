package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// A removed member's account row stays: other records refer to its ID. It is
// an account without a membership, and it keeps its username and email until
// someone is given them again. Then the old row is renamed and locked, and the
// person gets a new account, so no session, token, password, role or stored
// work of the old one comes back.

const removedAccount = `NOT EXISTS (SELECT 1 FROM workspace_memberships m WHERE m.user_id = users.id)`

// releaseByNameOrEmail frees the username and email for an account an owner
// adds, and returns the IDs of the removed accounts that held them.
func (s *Store) releaseByNameOrEmail(ctx context.Context, tx *sql.Tx, username, email string) ([]int, error) {
	return s.releaseRemoved(ctx, tx, `SELECT id, username FROM users WHERE `+removedAccount+`
		AND (lower(username) = lower(?) OR lower(email) = lower(NULLIF(?, '')))`, username, email)
}

// releaseByEmail frees the account that held an invited email. An invitee
// chooses their own username, so a username alone never frees one.
func (s *Store) releaseByEmail(ctx context.Context, tx *sql.Tx, email string) ([]int, error) {
	return s.releaseRemoved(ctx, tx, `SELECT id, username FROM users WHERE `+removedAccount+`
		AND lower(email) = lower(NULLIF(?, ''))`, email)
}

func (s *Store) releaseRemoved(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]int, error) {
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("find removed accounts: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "find removed accounts") }()
	var ids []int
	var names []string
	for rows.Next() {
		var id int
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return nil, fmt.Errorf("scan removed account: %w", err)
		}
		ids, names = append(ids, id), append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find removed accounts: %w", err)
	}
	// Closed before the updates: they need the connection.
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close removed accounts: %w", err)
	}
	for i, id := range ids {
		// A new username has no spaces, so nobody can be given this one.
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE users SET username = ?, email = NULL, password_hash = ?,
			reset_token = NULL, reset_token_expires = NULL WHERE id = ? AND `+removedAccount),
			fmt.Sprintf("%s (removed %d)", names[i], id), domain.LockedPasswordHash, id); err != nil {
			return nil, fmt.Errorf("release removed account %d: %w", id, err)
		}
	}
	return ids, nil
}

// dropOnboarding deletes the unused invitations and activation tokens of a
// member who is being removed, so none of them can bring the person back.
func (s *Store) dropOnboarding(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID int) error {
	var username, email string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT username, COALESCE(email, '') FROM users WHERE id = ?`), userID).Scan(&username, &email)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrUserNotFound
	}
	if err != nil {
		return fmt.Errorf("read removed member: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM member_onboarding WHERE workspace_id = ?
		AND ((kind = ? AND lower(username) = lower(?)) OR lower(email) = lower(NULLIF(?, '')))`),
		workspaceID, kindAdd, username, email); err != nil {
		return fmt.Errorf("drop onboarding of removed member: %w", err)
	}
	return nil
}

// replacedDetail records in an audit event which removed accounts gave up
// their username or email to the new one.
func replacedDetail(details map[string]string, ids []int) map[string]string {
	if len(ids) > 0 {
		list := make([]string, len(ids))
		for i, id := range ids {
			list[i] = fmt.Sprint(id)
		}
		details["replaces_user_id"] = strings.Join(list, ",")
	}
	return details
}
