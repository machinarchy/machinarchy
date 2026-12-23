package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// ---- environments ----------------------------------------------------------

// CreateEnvironment inserts an environment; names are unique per workspace
// ignoring case.
func (s *Store) CreateEnvironment(ctx context.Context, environment *domain.Environment) error {
	if environment == nil || environment.WorkspaceID <= 0 {
		return fmt.Errorf("%w: environment and workspace are required", domain.ErrInvalidInput)
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create environment transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "create environment")
	id, err := insertID(ctx, tx, s.bind(`INSERT INTO environments (workspace_id, name, description, protected, created_at) VALUES (?, ?, ?, ?, ?)`),
		environment.WorkspaceID, environment.Name, environment.Description, environment.Protected, sqldialect.Time(now))
	if err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return fmt.Errorf("%w: %w", domain.ErrEnvironmentAlreadyExists, err)
		}
		return fmt.Errorf("insert environment: %w", err)
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: environment.WorkspaceID, Action: domain.AuditEnvironmentCreated,
		TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(id),
		Details: map[string]string{"name": environment.Name, "protected": fmt.Sprint(environment.Protected)}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit create environment transaction: %w", err)
	}
	environment.ID, environment.CreatedAt = id, now
	return nil
}

func scanEnvironment(row interface{ Scan(...any) error }) (*domain.Environment, error) {
	environment := new(domain.Environment)
	var createdAt string
	if err := row.Scan(&environment.ID, &environment.WorkspaceID, &environment.Name, &environment.Description, &environment.Protected, &createdAt); err != nil {
		return nil, err
	}
	var err error
	if environment.CreatedAt, err = sqldialect.ParseTime(createdAt); err != nil {
		return nil, err
	}
	return environment, nil
}

// GetEnvironmentByID returns one environment of a workspace.
func (s *Store) GetEnvironmentByID(ctx context.Context, workspaceID domain.WorkspaceID, id int) (*domain.Environment, error) {
	if workspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", domain.ErrInvalidInput)
	}
	environment, err := scanEnvironment(s.db.QueryRowContext(ctx, s.bind(`SELECT id, workspace_id, name, description, protected, created_at
		FROM environments WHERE id = ? AND workspace_id = ?`), id, workspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrEnvironmentNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("query environment %d: %w", id, err)
	}
	return environment, nil
}

// ListEnvironments lists a workspace's environments by ID.
func (s *Store) ListEnvironments(ctx context.Context, workspaceID domain.WorkspaceID) ([]*domain.Environment, error) {
	if workspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", domain.ErrInvalidInput)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT id, workspace_id, name, description, protected, created_at
		FROM environments WHERE workspace_id = ? ORDER BY id`), workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list environments: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list environments") }()
	environments := make([]*domain.Environment, 0)
	for rows.Next() {
		environment, err := scanEnvironment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan environment: %w", err)
		}
		environments = append(environments, environment)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate environments: %w", err)
	}
	return environments, nil
}

// UpdateEnvironment renames, re-describes, protects or unprotects an
// environment. A change of the protection is audited in the same transaction.
func (s *Store) UpdateEnvironment(ctx context.Context, environment *domain.Environment) error {
	if environment == nil || environment.WorkspaceID <= 0 {
		return fmt.Errorf("%w: environment and workspace are required", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin update environment transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "update environment")
	var current string
	var wasProtected bool
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT name, protected FROM environments WHERE id = ? AND workspace_id = ?`),
		environment.ID, environment.WorkspaceID).Scan(&current, &wasProtected); errors.Is(err, sql.ErrNoRows) {
		return domain.ErrEnvironmentNotFound
	} else if err != nil {
		return fmt.Errorf("read environment %d: %w", environment.ID, err)
	}
	if strings.EqualFold(current, domain.DefaultEnvironmentName) && !strings.EqualFold(environment.Name, domain.DefaultEnvironmentName) {
		return domain.ErrDefaultEnvironment
	}
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE environments SET name = ?, description = ?, protected = ? WHERE id = ? AND workspace_id = ?`),
		environment.Name, environment.Description, environment.Protected, environment.ID, environment.WorkspaceID)
	if err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return fmt.Errorf("%w: %w", domain.ErrEnvironmentAlreadyExists, err)
		}
		return fmt.Errorf("update environment %d: %w", environment.ID, err)
	}
	if err := sqldialect.RowsAffected(result, domain.ErrEnvironmentNotFound); err != nil {
		return err
	}
	if wasProtected != environment.Protected {
		if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: environment.WorkspaceID, Action: domain.AuditEnvironmentProtection,
			TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(environment.ID),
			Details: map[string]string{"name": environment.Name, "protected": fmt.Sprint(environment.Protected)}}); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit update environment transaction: %w", err)
	}
	return nil
}

// DeleteEnvironment removes an environment and records it in the audit trail
// in one transaction. The event names the environment and counts the member
// roles and token scopes that went with it (ON DELETE CASCADE). A Host created
// after the count makes the delete fail on its foreign key; that answers
// ErrEnvironmentInUse like the count does.
func (s *Store) DeleteEnvironment(ctx context.Context, workspaceID domain.WorkspaceID, id int) error {
	if workspaceID <= 0 {
		return fmt.Errorf("%w: workspace ID must be positive", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin delete environment transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "delete environment")
	var name string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT name FROM environments WHERE id = ? AND workspace_id = ?`),
		id, workspaceID).Scan(&name); errors.Is(err, sql.ErrNoRows) {
		return domain.ErrEnvironmentNotFound
	} else if err != nil {
		return fmt.Errorf("read environment %d: %w", id, err)
	}
	if strings.EqualFold(name, domain.DefaultEnvironmentName) {
		return domain.ErrDefaultEnvironment
	}
	var hosts, roles, scopes int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM managed_hosts WHERE workspace_id = ? AND environment_id = ?`),
		workspaceID, id).Scan(&hosts); err != nil {
		return fmt.Errorf("count hosts of environment %d: %w", id, err)
	}
	if hosts > 0 {
		return domain.ErrEnvironmentInUse
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM member_environment_roles WHERE workspace_id = ? AND environment_id = ?`),
		workspaceID, id).Scan(&roles); err != nil {
		return fmt.Errorf("count member roles of environment %d: %w", id, err)
	}
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM api_token_environments WHERE environment_id = ?`),
		id).Scan(&scopes); err != nil {
		return fmt.Errorf("count token scopes of environment %d: %w", id, err)
	}
	result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM environments WHERE id = ? AND workspace_id = ?`), id, workspaceID)
	if err != nil {
		if sqldialect.IsForeignKeyViolation(err) {
			return fmt.Errorf("%w: %w", domain.ErrEnvironmentInUse, err)
		}
		return fmt.Errorf("delete environment %d: %w", id, err)
	}
	if err := sqldialect.RowsAffected(result, domain.ErrEnvironmentNotFound); err != nil {
		return err
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: domain.AuditEnvironmentDeleted,
		TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(id),
		Details: map[string]string{"name": name, "member_roles_removed": fmt.Sprint(roles), "token_scopes_removed": fmt.Sprint(scopes)}}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit delete environment transaction: %w", err)
	}
	return nil
}
