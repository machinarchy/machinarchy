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
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// ---- environments ----------------------------------------------------------

// auditLast records an event after everything else that txn.Run writes, also
// when the change of an environment is one part of an import.
func (s *Store) auditLast(ctx context.Context, tx *sql.Tx, event domain.AuditEvent) error {
	return txn.AuditLast(s.appendAudit)(ctx, tx, event)
}

const environmentColumns = `id, workspace_id, name, description, protected, COALESCE(access_profile_id, ''), created_at`

// setDefaultAccess changes the default access entry of an environment. The entry
// is held meanwhile, so that it is not removed at the same moment.
func (s *Store) setDefaultAccess(ctx context.Context, tx *sql.Tx, environment *domain.Environment, profileID string) error {
	var stored any
	if profileID != "" {
		query := `SELECT id FROM access_profiles WHERE workspace_id = ? AND id = ? AND deleted_at IS NULL`
		if s.dialect == sqldialect.PostgreSQL {
			query += ` FOR SHARE`
		}
		var found string
		if err := tx.QueryRowContext(ctx, s.bind(query), environment.WorkspaceID, profileID).Scan(&found); errors.Is(err, sql.ErrNoRows) {
			return domain.ErrDefaultAccessGone
		} else if err != nil {
			return fmt.Errorf("read access entry: %w", err)
		}
		stored = found
	}
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE environments SET access_profile_id = ? WHERE id = ? AND workspace_id = ?`),
		stored, environment.ID, environment.WorkspaceID); err != nil {
		return fmt.Errorf("set default access of environment %d: %w", environment.ID, err)
	}
	environment.AccessProfileID = profileID
	return s.auditLast(ctx, tx, domain.AuditEvent{WorkspaceID: environment.WorkspaceID, Action: domain.AuditEnvironmentAccess,
		TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(environment.ID),
		Details: map[string]string{"name": environment.Name, "access_profile_id": profileID}})
}

// CreateEnvironment inserts an environment; names are unique per workspace
// ignoring case.
func (s *Store) CreateEnvironment(ctx context.Context, environment *domain.Environment) error {
	if environment == nil || environment.WorkspaceID <= 0 {
		return fmt.Errorf("%w: environment and workspace are required", domain.ErrInvalidInput)
	}
	now := time.Now().UTC()
	return txn.Run(ctx, s.db, s.logger, "create environment", func(ctx context.Context, tx *sql.Tx) error {
		id, err := insertID(ctx, tx, s.bind(`INSERT INTO environments (workspace_id, name, description, protected, created_at) VALUES (?, ?, ?, ?, ?)`),
			environment.WorkspaceID, environment.Name, environment.Description, environment.Protected, sqldialect.Time(now))
		if err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return fmt.Errorf("%w: %w", domain.ErrEnvironmentAlreadyExists, err)
			}
			return fmt.Errorf("insert environment: %w", err)
		}
		if err := s.auditLast(ctx, tx, domain.AuditEvent{WorkspaceID: environment.WorkspaceID, Action: domain.AuditEnvironmentCreated,
			TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(id),
			Details: map[string]string{"name": environment.Name, "protected": fmt.Sprint(environment.Protected)}}); err != nil {
			return err
		}
		environment.ID, environment.CreatedAt = id, now
		if environment.AccessProfileID == "" {
			return nil
		}
		return s.setDefaultAccess(ctx, tx, environment, environment.AccessProfileID)
	})
}

func scanEnvironment(row interface{ Scan(...any) error }) (*domain.Environment, error) {
	environment := new(domain.Environment)
	var createdAt string
	if err := row.Scan(&environment.ID, &environment.WorkspaceID, &environment.Name, &environment.Description, &environment.Protected, &environment.AccessProfileID, &createdAt); err != nil {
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
	environment, err := scanEnvironment(txn.Reader(ctx, s.db).QueryRowContext(ctx, s.bind(`SELECT `+environmentColumns+`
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
	rows, err := txn.Reader(ctx, s.db).QueryContext(ctx, s.bind(`SELECT `+environmentColumns+`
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
// environment. The row is locked before the protection is judged, so a
// protection made at the same moment is seen and kept. A change of the
// protection is audited in the same transaction.
func (s *Store) UpdateEnvironment(ctx context.Context, change domain.EnvironmentChange) (*domain.Environment, error) {
	if change.WorkspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", domain.ErrInvalidInput)
	}
	return txn.Value(ctx, s.db, s.logger, "update environment", func(ctx context.Context, tx *sql.Tx) (*domain.Environment, error) {
		return s.updateEnvironment(ctx, tx, change)
	})
}

func (s *Store) updateEnvironment(ctx context.Context, tx *sql.Tx, change domain.EnvironmentChange) (*domain.Environment, error) {
	query := `SELECT ` + environmentColumns + ` FROM environments WHERE id = ? AND workspace_id = ?`
	if s.dialect == sqldialect.PostgreSQL { // SQLite has one writer at a time
		query += ` FOR UPDATE`
	}
	environment, err := scanEnvironment(tx.QueryRowContext(ctx, s.bind(query), change.ID, change.WorkspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrEnvironmentNotFound
	} else if err != nil {
		return nil, fmt.Errorf("read environment %d: %w", change.ID, err)
	}
	if strings.EqualFold(environment.Name, domain.DefaultEnvironmentName) && !strings.EqualFold(change.Name, domain.DefaultEnvironmentName) {
		return nil, domain.ErrDefaultEnvironment
	}
	wasProtected := environment.Protected
	if change.Protected != nil {
		environment.Protected = *change.Protected
	}
	if wasProtected && !environment.Protected && !change.MayUnprotect {
		return nil, domain.ErrEnvironmentUnprotectOwnerOnly
	}
	environment.Name, environment.Description = change.Name, change.Description
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE environments SET name = ?, description = ?, protected = ? WHERE id = ? AND workspace_id = ?`),
		environment.Name, environment.Description, environment.Protected, environment.ID, environment.WorkspaceID)
	if err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return nil, fmt.Errorf("%w: %w", domain.ErrEnvironmentAlreadyExists, err)
		}
		return nil, fmt.Errorf("update environment %d: %w", environment.ID, err)
	}
	if err := sqldialect.RowsAffected(result, domain.ErrEnvironmentNotFound); err != nil {
		return nil, err
	}
	if wasProtected != environment.Protected {
		if err := s.auditLast(ctx, tx, domain.AuditEvent{WorkspaceID: environment.WorkspaceID, Action: domain.AuditEnvironmentProtection,
			TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(environment.ID),
			Details: map[string]string{"name": environment.Name, "protected": fmt.Sprint(environment.Protected)}}); err != nil {
			return nil, err
		}
	}
	if change.AccessProfileID != nil && *change.AccessProfileID != environment.AccessProfileID {
		if err := s.setDefaultAccess(ctx, tx, environment, *change.AccessProfileID); err != nil {
			return nil, err
		}
	}
	return environment, nil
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
	return txn.Run(ctx, s.db, s.logger, "delete environment", func(ctx context.Context, tx *sql.Tx) error {
		return s.deleteEnvironment(ctx, tx, workspaceID, id)
	})
}

func (s *Store) deleteEnvironment(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, id int) error {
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
	use, err := s.environmentUse(ctx, tx, workspaceID, id)
	if err != nil {
		return err
	}
	if use.Hosts > 0 {
		return domain.ErrEnvironmentInUse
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
	return s.auditLast(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: domain.AuditEnvironmentDeleted,
		TargetType: domain.AuditTargetEnvironment, TargetID: fmt.Sprint(id),
		Details: map[string]string{"name": name, "member_roles_removed": fmt.Sprint(use.Members), "token_scopes_removed": fmt.Sprint(use.Tokens)}})
}

// EnvironmentUse implements domain.EnvironmentStore.
func (s *Store) EnvironmentUse(ctx context.Context, workspaceID domain.WorkspaceID, id int) (domain.EnvironmentUse, error) {
	return s.environmentUse(ctx, txn.Reader(ctx, s.db), workspaceID, id)
}

func (s *Store) environmentUse(ctx context.Context, reader interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}, workspaceID domain.WorkspaceID, id int) (domain.EnvironmentUse, error) {
	var use domain.EnvironmentUse
	if err := reader.QueryRowContext(ctx, s.bind(`SELECT
		(SELECT COUNT(*) FROM managed_hosts WHERE workspace_id = ? AND environment_id = ?),
		(SELECT COUNT(*) FROM member_environment_roles WHERE workspace_id = ? AND environment_id = ?),
		(SELECT COUNT(*) FROM api_token_environments WHERE environment_id = ?)`),
		workspaceID, id, workspaceID, id, id).Scan(&use.Hosts, &use.Members, &use.Tokens); err != nil {
		return use, fmt.Errorf("count what uses environment %d: %w", id, err)
	}
	return use, nil
}
