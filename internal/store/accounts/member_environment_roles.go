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

var _ domain.MemberEnvironmentRoleStore = (*Store)(nil)

// SetMemberEnvironmentRole sets or replaces a member's role in one environment
// and audits the change in the same transaction.
func (s *Store) SetMemberEnvironmentRole(ctx context.Context, workspaceID domain.WorkspaceID, userID, environmentID int, role domain.Role) error {
	if !domain.ValidEnvironmentRole(role) {
		return domain.ErrEnvironmentRoleInvalid
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member environment role transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "member environment role")

	name, err := s.memberEnvironmentContext(ctx, tx, workspaceID, userID, environmentID)
	if err != nil {
		return err
	}
	previous, err := s.currentEnvironmentRole(ctx, tx, workspaceID, userID, environmentID)
	if err != nil {
		return err
	}
	if previous == string(role) {
		return nil // already set; nothing to change or record
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO member_environment_roles
		(workspace_id, user_id, environment_id, role, created_at) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, user_id, environment_id) DO UPDATE SET role = excluded.role`),
		workspaceID, userID, environmentID, string(role), sqldialect.Time(time.Now())); err != nil {
		return fmt.Errorf("set member environment role: %w", err)
	}
	if err := s.auditEnvironmentRole(ctx, tx, workspaceID, userID, environmentID, name, previous, string(role)); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member environment role transaction: %w", err)
	}
	return nil
}

// ClearMemberEnvironmentRole removes a member's role in one environment.
func (s *Store) ClearMemberEnvironmentRole(ctx context.Context, workspaceID domain.WorkspaceID, userID, environmentID int) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin member environment role transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "member environment role")

	name, err := s.memberEnvironmentContext(ctx, tx, workspaceID, userID, environmentID)
	if err != nil {
		return err
	}
	previous, err := s.currentEnvironmentRole(ctx, tx, workspaceID, userID, environmentID)
	if err != nil {
		return err
	}
	if previous == "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM member_environment_roles
		WHERE workspace_id = ? AND user_id = ? AND environment_id = ?`), workspaceID, userID, environmentID); err != nil {
		return fmt.Errorf("clear member environment role: %w", err)
	}
	if err := s.auditEnvironmentRole(ctx, tx, workspaceID, userID, environmentID, name, previous, "none"); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit member environment role transaction: %w", err)
	}
	return nil
}

// MemberEnvironmentRoles returns a member's environment roles keyed by environment ID.
func (s *Store) MemberEnvironmentRoles(ctx context.Context, workspaceID domain.WorkspaceID, userID int) (map[int]domain.Role, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT environment_id, role FROM member_environment_roles
		WHERE workspace_id = ? AND user_id = ?`), workspaceID, userID)
	if err != nil {
		return nil, fmt.Errorf("list member environment roles: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list member environment roles") }()
	roles := make(map[int]domain.Role)
	for rows.Next() {
		var id int
		var role string
		if err := rows.Scan(&id, &role); err != nil {
			return nil, fmt.Errorf("scan member environment role: %w", err)
		}
		roles[id] = domain.Role(role)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate member environment roles: %w", err)
	}
	return roles, nil
}

// memberEnvironmentContext checks that the member and the environment belong to
// the workspace and returns the environment's name for the audit event. It locks
// the membership, so that the role read next is still the earlier one when the
// event is written.
func (s *Store) memberEnvironmentContext(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID, environmentID int) (string, error) {
	query := `SELECT 1 FROM workspace_memberships WHERE workspace_id = ? AND user_id = ?`
	if s.dialect == sqldialect.PostgreSQL {
		query += ` FOR NO KEY UPDATE`
	}
	var one int
	err := tx.QueryRowContext(ctx, s.bind(query), workspaceID, userID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrUserNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read workspace membership: %w", err)
	}
	var name string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT name FROM environments WHERE workspace_id = ? AND id = ?`),
		workspaceID, environmentID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrEnvironmentNotFound
	}
	if err != nil {
		return "", fmt.Errorf("read environment: %w", err)
	}
	return name, nil
}

func (s *Store) currentEnvironmentRole(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID, environmentID int) (string, error) {
	var previous string
	err := tx.QueryRowContext(ctx, s.bind(`SELECT role FROM member_environment_roles
		WHERE workspace_id = ? AND user_id = ? AND environment_id = ?`), workspaceID, userID, environmentID).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read member environment role: %w", err)
	}
	return previous, nil
}

func (s *Store) auditEnvironmentRole(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, userID, environmentID int, name, previous, next string) error {
	if previous == "" {
		previous = "none"
	}
	return s.appendAudit(ctx, tx, domain.AuditEvent{
		WorkspaceID: workspaceID, Action: domain.AuditMemberEnvironmentRoleChanged,
		TargetType: domain.AuditTargetUser, TargetID: fmt.Sprint(userID),
		Details: map[string]string{"environment_id": fmt.Sprint(environmentID), "environment": name,
			"previous_role": previous, "new_role": next},
	})
}

// memberEnvironmentRoleRows loads every environment role of a workspace, for the member list.
func (s *Store) memberEnvironmentRoleRows(ctx context.Context, workspaceID domain.WorkspaceID) (map[int][]domain.MemberEnvironmentRole, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT member_environment_roles.user_id, environments.id, environments.name,
		member_environment_roles.role FROM member_environment_roles
		JOIN environments ON environments.id = member_environment_roles.environment_id
		WHERE member_environment_roles.workspace_id = ? ORDER BY member_environment_roles.user_id, environments.name`), workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list environment roles: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list environment roles") }()
	byUser := make(map[int][]domain.MemberEnvironmentRole)
	for rows.Next() {
		var userID int
		var item domain.MemberEnvironmentRole
		var role string
		if err := rows.Scan(&userID, &item.EnvironmentID, &item.Environment, &role); err != nil {
			return nil, fmt.Errorf("scan environment role: %w", err)
		}
		item.Role = domain.Role(role)
		byUser[userID] = append(byUser[userID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate environment roles: %w", err)
	}
	return byUser, nil
}
