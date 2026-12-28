package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const hostRelationshipColumns = `id,workspace_id,from_host_id,from_service,to_host_id,to_service,created_at,created_by`

//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) CreateHostRelationship(ctx context.Context, relationship *resource.HostRelationship) error {
	if relationship == nil {
		return fmt.Errorf("%w: host relationship is required", resource.ErrInvalidResource)
	}
	if err := relationship.Validate(); err != nil {
		return err
	}
	hosts := []resource.ID{relationship.From.HostID}
	if relationship.To.HostID != relationship.From.HostID {
		hosts = append(hosts, relationship.To.HostID)
	}
	return s.inTx(ctx, "host relationship creation", func(ctx context.Context, tx *sql.Tx) error {
		// Taken before the workspace row, so that this cannot deadlock with a
		// Host deletion.
		if err := s.core.KeepHosts(ctx, tx, relationship.WorkspaceID, hosts...); err != nil {
			return err
		}
		// The workspace row is held until commit, so that concurrent creations
		// cannot pass a limit together.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE workspaces SET id=id WHERE id=?`), relationship.WorkspaceID)
		if err != nil {
			return fmt.Errorf("lock workspace: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrInvalidResource); err != nil {
			return err
		}
		var total int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM host_relationships WHERE workspace_id=?`),
			relationship.WorkspaceID).Scan(&total); err != nil {
			return fmt.Errorf("count host relationships: %w", err)
		}
		if total >= resource.MaxHostRelationships {
			return resource.ErrHostRelationshipLimit
		}
		for _, id := range hosts {
			var found, named int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT
				(SELECT COUNT(*) FROM managed_hosts WHERE workspace_id=? AND id=?),
				(SELECT COUNT(*) FROM host_relationships WHERE workspace_id=? AND (from_host_id=? OR to_host_id=?))`),
				relationship.WorkspaceID, string(id), relationship.WorkspaceID, string(id), string(id)).Scan(&found, &named); err != nil {
				return fmt.Errorf("check host relationship end: %w", err)
			}
			if found == 0 {
				return resource.ErrHostNotFound
			}
			if named >= resource.MaxHostRelationshipsPerHost {
				return resource.ErrHostRelationshipHostLimit
			}
		}
		// #nosec G202 -- hostRelationshipColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO host_relationships(`+hostRelationshipColumns+`) VALUES(?,?,?,?,?,?,?,?)`),
			string(relationship.ID), relationship.WorkspaceID, string(relationship.From.HostID), relationship.From.Service,
			string(relationship.To.HostID), relationship.To.Service, sqldialect.Time(relationship.CreatedAt), relationship.CreatedBy); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert host relationship: %w", err)
		}
		return s.auditHostRelationship(ctx, tx, domain.AuditHostRelationshipCreated, relationship)
	})
}

func (s *Store) ListHostRelationships(ctx context.Context, workspaceID domain.WorkspaceID, hostID, after resource.ID, limit int) ([]resource.HostRelationship, error) {
	where, args := `workspace_id=? AND id>?`, []any{workspaceID, string(after)}
	if hostID != "" {
		where += ` AND (from_host_id=? OR to_host_id=?)`
		args = append(args, string(hostID), string(hostID))
	}
	// #nosec G202 -- the columns and clauses are constants; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+hostRelationshipColumns+` FROM host_relationships WHERE `+where+` ORDER BY id LIMIT ?`),
		append(args, resource.PageLimit(limit))...)
	if err != nil {
		return nil, fmt.Errorf("query host relationships: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query host relationships") }()
	found := []resource.HostRelationship{}
	for rows.Next() {
		item, err := scanHostRelationship(rows.Scan)
		if err != nil {
			return nil, err
		}
		found = append(found, *item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate host relationships: %w", err)
	}
	return found, nil
}

func (s *Store) DeleteHostRelationship(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) error {
	return s.inTx(ctx, "host relationship delete", func(ctx context.Context, tx *sql.Tx) error {
		// #nosec G202 -- hostRelationshipColumns is a constant.
		row := tx.QueryRowContext(ctx, s.bind(`DELETE FROM host_relationships WHERE workspace_id=? AND id=? RETURNING `+hostRelationshipColumns),
			workspaceID, string(id))
		deleted, err := scanHostRelationship(row.Scan)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrHostRelationshipNotFound
		}
		if err != nil {
			return err
		}
		return s.auditHostRelationship(ctx, tx, domain.AuditHostRelationshipDeleted, deleted)
	})
}

// deleteHostRelationshipsOf deletes the relationships naming a Host, each with
// its own audit event, in the transaction that deletes the Host.
func (s *Store) deleteHostRelationshipsOf(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, hostID resource.ID) error {
	if s.dialect == sqldialect.PostgreSQL {
		// Two Hosts deleted at once can share several relationships.
		if _, err := tx.ExecContext(ctx, s.bind(`SELECT id FROM host_relationships WHERE workspace_id=? AND (from_host_id=? OR to_host_id=?) ORDER BY id FOR UPDATE`),
			workspaceID, string(hostID), string(hostID)); err != nil {
			return fmt.Errorf("lock host relationships of a Host: %w", err)
		}
	}
	// #nosec G202 -- hostRelationshipColumns is a constant.
	rows, err := tx.QueryContext(ctx, s.bind(`DELETE FROM host_relationships WHERE workspace_id=? AND (from_host_id=? OR to_host_id=?) RETURNING `+hostRelationshipColumns),
		workspaceID, string(hostID), string(hostID))
	if err != nil {
		return fmt.Errorf("delete host relationships of a Host: %w", err)
	}
	// Read all before auditing: the transaction has one connection.
	defer func() { sqldialect.CloseRows(rows, s.logger, "delete host relationships of a Host") }()
	var deleted []*resource.HostRelationship
	for rows.Next() {
		item, err := scanHostRelationship(rows.Scan)
		if err != nil {
			return err
		}
		deleted = append(deleted, item)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("delete host relationships of a Host: %w", err)
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close deleted host relationships: %w", err)
	}
	for _, item := range deleted {
		if err := s.auditHostRelationship(ctx, tx, domain.AuditHostRelationshipDeleted, item); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) auditHostRelationship(ctx context.Context, tx *sql.Tx, action string, relationship *resource.HostRelationship) error {
	return s.audit(ctx, tx, relationship.WorkspaceID, action, domain.AuditTargetHostRelationship, string(relationship.ID), map[string]string{
		"from_host": string(relationship.From.HostID), "from_service": relationship.From.Service,
		"to_host": string(relationship.To.HostID), "to_service": relationship.To.Service})
}

func scanHostRelationship(scan func(...any) error) (*resource.HostRelationship, error) {
	var item resource.HostRelationship
	var created string
	if err := scan(&item.ID, &item.WorkspaceID, &item.From.HostID, &item.From.Service,
		&item.To.HostID, &item.To.Service, &created, &item.CreatedBy); err != nil {
		return nil, fmt.Errorf("read host relationship: %w", err)
	}
	var err error
	if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	return &item, nil
}
