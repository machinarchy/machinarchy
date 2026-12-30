package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.MemberGrantStore = (*Store)(nil)

// recordGrant writes in tx that grantedBy set up the account userID. The latest
// time is kept for each account and granter. grantedBy 0 is nobody: no row.
func (s *Store) recordGrant(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID, grantedBy int, at time.Time) error {
	if grantedBy == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO member_grants (workspace_id, user_id, granted_by, granted_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT (workspace_id, user_id, granted_by) DO UPDATE SET granted_at = excluded.granted_at
			WHERE excluded.granted_at > member_grants.granted_at`), workspaceID, userID, grantedBy, sqldialect.Time(at)); err != nil {
		return fmt.Errorf("record who set up the account: %w", err)
	}
	return nil
}

// ListMemberGrants implements domain.MemberGrantStore.
func (s *Store) ListMemberGrants(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time) ([]domain.MemberGrant, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT g.user_id, u.username, g.granted_by, b.username, g.granted_at
		FROM member_grants g JOIN users u ON u.id = g.user_id JOIN users b ON b.id = g.granted_by
		WHERE g.workspace_id = ? AND g.granted_at >= ? ORDER BY g.user_id, g.granted_by`), workspaceID, sqldialect.Time(since))
	if err != nil {
		return nil, fmt.Errorf("list member grants: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list member grants") }()
	grants := []domain.MemberGrant{}
	for rows.Next() {
		var grant domain.MemberGrant
		var at string
		if err := rows.Scan(&grant.UserID, &grant.Username, &grant.GrantedBy, &grant.GrantedByName, &at); err != nil {
			return nil, fmt.Errorf("scan member grant: %w", err)
		}
		if grant.GrantedAt, err = sqldialect.ParseTime(at); err != nil {
			return nil, err
		}
		grants = append(grants, grant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list member grants: %w", err)
	}
	return grants, nil
}

// CountOwners implements domain.MemberGrantStore.
func (s *Store) CountOwners(ctx context.Context, workspaceID domain.WorkspaceID) (int, time.Time, error) {
	return core.CountOwners(ctx, s.db, s.dialect, workspaceID)
}

// ListOwners implements domain.MemberGrantStore.
func (s *Store) ListOwners(ctx context.Context, workspaceID domain.WorkspaceID) ([]int, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT user_id FROM workspace_memberships WHERE workspace_id = ? AND role = 'owner' ORDER BY user_id`), workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list owners: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list owners") }()
	var owners []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan owner: %w", err)
		}
		owners = append(owners, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list owners: %w", err)
	}
	return owners, nil
}

// recordOwnerLost writes in tx that the workspace lost an owner now.
func (s *Store) recordOwnerLost(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID) error {
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE workspaces SET owner_lost_at = ? WHERE id = ?`), sqldialect.Time(time.Now()), workspaceID); err != nil {
		return fmt.Errorf("record that an owner is gone: %w", err)
	}
	return nil
}

// FirstAccountCreatedAt implements domain.MemberGrantStore. Account rows are
// never deleted, so this is when the server was set up; workspaces.created_at
// is a constant.
func (s *Store) FirstAccountCreatedAt(ctx context.Context) (time.Time, error) {
	var created sql.NullString
	if err := s.db.QueryRowContext(ctx, `SELECT MIN(created_at) FROM users`).Scan(&created); err != nil {
		return time.Time{}, fmt.Errorf("read the oldest account: %w", err)
	}
	if !created.Valid {
		return time.Time{}, errors.New("read the oldest account: there is no account")
	}
	return sqldialect.ParseTime(created.String)
}
