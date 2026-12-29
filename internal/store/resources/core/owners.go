package core

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// memberLockClass namespaces the advisory lock for role changes ("ME").
const memberLockClass = 0x4D45

// LockMembers lets one transaction at a time change or count the roles of a
// workspace, until tx ends. SQLite uses one connection and needs no lock.
func LockMembers(ctx context.Context, tx *sql.Tx, dialect sqldialect.Dialect, workspaceID domain.WorkspaceID) error {
	if dialect != sqldialect.PostgreSQL {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, memberLockClass, workspaceID); err != nil {
		return fmt.Errorf("lock workspace members: %w", err)
	}
	return nil
}

// CountOwners returns how many owners the workspace has, and when one last was
// removed or lost the role; the zero time is never.
func CountOwners(ctx context.Context, q QueryRower, dialect sqldialect.Dialect, workspaceID domain.WorkspaceID) (int, time.Time, error) {
	var owners int
	var lost sql.NullString
	if err := q.QueryRowContext(ctx, dialect.Bind(`SELECT (SELECT COUNT(*) FROM workspace_memberships m WHERE m.workspace_id = w.id AND m.role = 'owner'),
		w.owner_lost_at FROM workspaces w WHERE w.id = ?`), workspaceID).Scan(&owners, &lost); err != nil {
		return 0, time.Time{}, fmt.Errorf("count owners: %w", err)
	}
	at, err := sqldialect.ParseNullTime(lost)
	if err != nil || at == nil {
		return owners, time.Time{}, err
	}
	return owners, *at, nil
}

// KeepOnlyOwner refuses with ErrConflict unless userID is the only owner who may
// confirm a change alone at that time, and keeps it so until tx ends. The service
// judged it before (ADR-123 §6), but another owner can have come or gone since.
func (c *Core) KeepOnlyOwner(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID int, at time.Time) error {
	if err := LockMembers(ctx, tx, c.Dialect, workspaceID); err != nil {
		return err
	}
	owners, lost, err := CountOwners(ctx, tx, c.Dialect, workspaceID)
	if err != nil {
		return err
	}
	var role string
	if err := tx.QueryRowContext(ctx, c.Bind(`SELECT COALESCE((SELECT role FROM workspace_memberships WHERE workspace_id = ? AND user_id = ?), '')`),
		workspaceID, userID).Scan(&role); err != nil {
		return fmt.Errorf("read the role of who confirms: %w", err)
	}
	if owners != 1 || role != string(domain.RoleOwner) || (!lost.IsZero() && at.Before(lost.Add(domain.OnlyOwnerWait))) {
		return fmt.Errorf("%w: only the one owner of the workspace confirms a change alone", resource.ErrConflict)
	}
	return nil
}
