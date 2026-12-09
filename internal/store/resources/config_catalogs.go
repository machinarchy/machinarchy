package resources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.ConfigCatalogRepository = (*Store)(nil)

const catalogColumns = `workspace_id,assignment_id,host_id,catalog_id,agent_id,assignment_version,revision,issued_at,expires_at,interval_seconds,excluded_items,envelope`

func scanCatalog(row rowScanner) (*resource.ConfigCatalog, error) {
	var c resource.ConfigCatalog
	var issued, expires, excluded, envelope string
	if err := row.Scan(&c.WorkspaceID, &c.AssignmentID, &c.HostID, &c.CatalogID, &c.AgentID, &c.AssignmentVersion, &c.Revision,
		&issued, &expires, &c.IntervalSeconds, &excluded, &envelope); err != nil {
		return nil, err
	}
	var err error
	if c.IssuedAt, err = sqldialect.ParseTime(issued); err != nil {
		return nil, err
	}
	if c.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if err := decodeJSON(excluded, &c.ExcludedItems); err != nil {
		return nil, err
	}
	c.Envelope = []byte(envelope)
	return &c, nil
}

// GetConfigCatalog implements resource.ConfigCatalogRepository.
func (s *Store) GetConfigCatalog(ctx context.Context, workspaceID int, assignmentID, hostID resource.ID) (*resource.ConfigCatalog, error) {
	// #nosec G202 -- catalogColumns is a constant.
	c, err := scanCatalog(s.db.QueryRowContext(ctx, s.bind(`SELECT `+catalogColumns+` FROM config_catalogs WHERE workspace_id=? AND assignment_id=? AND host_id=?`),
		workspaceID, string(assignmentID), string(hostID)))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigCatalogNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get config catalog: %w", err)
	}
	return c, nil
}

// ListConfigCatalogs implements resource.ConfigCatalogRepository.
func (s *Store) ListConfigCatalogs(ctx context.Context, workspaceID int, assignmentID resource.ID) ([]resource.ConfigCatalog, error) {
	// #nosec G202 -- catalogColumns is a constant.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+catalogColumns+` FROM config_catalogs WHERE workspace_id=? AND assignment_id=? ORDER BY host_id`),
		workspaceID, string(assignmentID))
	if err != nil {
		return nil, fmt.Errorf("list config catalogs: %w", err)
	}
	defer sqldialect.CloseRows(rows, s.logger, "list config catalogs")
	found := []resource.ConfigCatalog{}
	for rows.Next() {
		c, err := scanCatalog(rows)
		if err != nil {
			return nil, fmt.Errorf("read config catalog: %w", err)
		}
		found = append(found, *c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config catalogs: %w", err)
	}
	return found, nil
}

// SaveConfigCatalog implements resource.ConfigCatalogRepository. The write is
// refused with ErrConflict unless its revision is higher than the stored one, and
// with ErrConfigAssignmentNotFound when the assignment is gone or changed since
// the catalog was made.
func (s *Store) SaveConfigCatalog(ctx context.Context, c *resource.ConfigCatalog) error {
	if c == nil || c.WorkspaceID <= 0 || c.AssignmentID.Validate() != nil || c.HostID.Validate() != nil || c.CatalogID == "" ||
		c.AgentID == "" || c.Revision < 1 || len(c.Envelope) == 0 {
		return fmt.Errorf("%w: invalid config catalog", resource.ErrInvalidResource)
	}
	excluded, err := encodeJSON(c.ExcludedItems)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "config catalog save", func(tx *sql.Tx) error {
		current, err := s.queryAssignments(ctx, tx, `workspace_id=? AND id=?`, c.WorkspaceID, string(c.AssignmentID))
		if err != nil {
			return err
		}
		if len(current) == 0 || current[0].ResourceVersion != c.AssignmentVersion {
			return resource.ErrConfigAssignmentNotFound
		}
		// #nosec G202 -- catalogColumns is a constant.
		result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_catalogs(`+catalogColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?)
			ON CONFLICT(assignment_id,host_id) DO UPDATE SET catalog_id=excluded.catalog_id, agent_id=excluded.agent_id,
			assignment_version=excluded.assignment_version, revision=excluded.revision, issued_at=excluded.issued_at,
			expires_at=excluded.expires_at, interval_seconds=excluded.interval_seconds, excluded_items=excluded.excluded_items,
			envelope=excluded.envelope WHERE config_catalogs.revision<excluded.revision`),
			c.WorkspaceID, string(c.AssignmentID), string(c.HostID), c.CatalogID, c.AgentID, c.AssignmentVersion, c.Revision,
			sqldialect.Time(c.IssuedAt), sqldialect.Time(c.ExpiresAt), c.IntervalSeconds, excluded, string(c.Envelope))
		if err != nil {
			return fmt.Errorf("save config catalog: %w", err)
		}
		return sqldialect.RowsAffected(result, resource.ErrConflict)
	})
}
