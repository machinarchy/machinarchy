package resources

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.HostPackagesRepository = (*Store)(nil)

// packageInsertBatch keeps one insert well below both databases' parameter
// limits.
const packageInsertBatch = 200

// SaveHostPackages implements resource.HostPackagesRepository. Like facts it
// changes nothing on the Host row and is not audited.
func (s *Store) SaveHostPackages(ctx context.Context, packages resource.HostPackages) error {
	if err := packages.Validate(time.Now()); err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Host packages: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "save Host packages")
	if err := s.savePackages(ctx, tx, packages); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Host packages: %w", err)
	}
	return nil
}

// savePackages replaces a Host's inventory with a validated, newer one.
func (s *Store) savePackages(ctx context.Context, tx *sql.Tx, packages resource.HostPackages) error {
	truncated := 0
	if packages.Truncated {
		truncated = 1
	}
	// Selecting from managed_hosts drops the inventory of a Host that is gone
	// or in another workspace. The casts give PostgreSQL the parameter types.
	saved, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_inventories (host_id, workspace_id, collected_at_ns, manager, truncated)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS INTEGER) FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET collected_at_ns = excluded.collected_at_ns, manager = excluded.manager,
		truncated = excluded.truncated WHERE excluded.collected_at_ns > managed_host_inventories.collected_at_ns`),
		packages.CollectedAt.UnixNano(), packages.Manager, truncated, packages.WorkspaceID, string(packages.HostID))
	if err != nil {
		return fmt.Errorf("save Host inventory: %w", err)
	}
	// Nothing written means nothing to replace. Otherwise the header is locked
	// until commit, so writers of one Host take turns.
	if n, err := saved.RowsAffected(); err != nil {
		return fmt.Errorf("save Host inventory: %w", err)
	} else if n == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM managed_host_packages WHERE host_id = ?`), string(packages.HostID)); err != nil {
		return fmt.Errorf("clear Host packages: %w", err)
	}
	packages.Packages = append([]resource.HostPackage(nil), packages.Packages...)
	packages.Normalize()
	for rest := packages.Packages; len(rest) > 0; {
		batch := rest[:min(len(rest), packageInsertBatch)]
		rest = rest[len(batch):]
		args := make([]any, 0, 4*len(batch))
		for _, p := range batch {
			args = append(args, string(packages.HostID), p.Name, p.Version, p.Architecture)
		}
		// The concatenated part is placeholders only.
		query := `INSERT INTO managed_host_packages (host_id, name, version, architecture) VALUES ` +
			strings.TrimSuffix(strings.Repeat("(?, ?, ?, ?),", len(batch)), ",")
		if _, err := tx.ExecContext(ctx, s.bind(query), args...); err != nil {
			return fmt.Errorf("save Host packages: %w", err)
		}
	}
	return nil
}

// GetHostPackages implements resource.HostPackagesRepository.
func (s *Store) GetHostPackages(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostPackages, error) {
	// One statement, so a concurrent replacement cannot mix two inventories.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.collected_at_ns, i.manager, i.truncated, p.name, p.version, p.architecture
		FROM managed_host_inventories i JOIN managed_host_packages p ON p.host_id = i.host_id
		WHERE i.workspace_id = ? AND i.host_id = ?`), workspaceID, string(hostID))
	if err != nil {
		return nil, fmt.Errorf("get Host packages: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "get Host packages") }()
	found := &resource.HostPackages{WorkspaceID: workspaceID, HostID: hostID}
	for rows.Next() {
		var collected int64
		var truncated int
		var p resource.HostPackage
		if err := rows.Scan(&collected, &found.Manager, &truncated, &p.Name, &p.Version, &p.Architecture); err != nil {
			return nil, fmt.Errorf("get Host packages: %w", err)
		}
		found.CollectedAt, found.Truncated = time.Unix(0, collected).UTC(), truncated == 1
		found.Packages = append(found.Packages, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("get Host packages: %w", err)
	}
	if len(found.Packages) == 0 {
		return nil, resource.ErrHostPackagesNotFound
	}
	// The databases collate differently.
	found.Normalize()
	return found, nil
}

// ListPackageSelections implements resource.HostPackagesRepository.
func (s *Store) ListPackageSelections(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []resource.ID, names []string) (map[resource.ID]*resource.PackageSelection, error) {
	if len(hostIDs) > resource.MaxPageSize || len(names) > resource.MaxSelectionPackageNames {
		return nil, fmt.Errorf("%w: packages are read for at most %d Hosts and %d names at once",
			resource.ErrInvalidResource, resource.MaxPageSize, resource.MaxSelectionPackageNames)
	}
	found := make(map[resource.ID]*resource.PackageSelection, len(hostIDs))
	if len(hostIDs) == 0 || len(names) == 0 {
		return found, nil
	}
	args := make([]any, 0, len(names)+1+len(hostIDs))
	for _, name := range names {
		args = append(args, name)
	}
	args = append(args, workspaceID)
	for _, id := range hostIDs {
		args = append(args, string(id))
	}
	// One statement, so the truncated flag and the rows are of one inventory.
	// The left join keeps a Host that lists none of the names: its inventory
	// is what makes "not installed" known. The concatenated parts are
	// placeholders only.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT i.host_id, i.truncated, p.name, p.version FROM managed_host_inventories i
		LEFT JOIN managed_host_packages p ON p.host_id = i.host_id AND p.name IN (`+placeholders(len(names))+`)
		WHERE i.workspace_id = ? AND i.host_id IN (`+placeholders(len(hostIDs))+`)`), args...)
	if err != nil {
		return nil, fmt.Errorf("list Host package selections: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list Host package selections") }()
	for rows.Next() {
		var id string
		var truncated int
		var name, version sql.NullString
		if err := rows.Scan(&id, &truncated, &name, &version); err != nil {
			return nil, fmt.Errorf("list Host package selections: %w", err)
		}
		selection := found[resource.ID(id)]
		if selection == nil {
			selection = &resource.PackageSelection{Truncated: truncated == 1, Installed: map[string][]string{}}
			found[resource.ID(id)] = selection
		}
		if name.Valid {
			selection.Installed[name.String] = append(selection.Installed[name.String], version.String)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list Host package selections: %w", err)
	}
	return found, nil
}

// ListHostsDueForPackages implements resource.HostPackagesRepository. As for
// facts, a refresh is a system.packages Operation with no creator.
func (s *Store) ListHostsDueForPackages(ctx context.Context, cutoff time.Time, after resource.HostKey, limit int) ([]resource.FactsDueHost, error) {
	if cutoff.IsZero() || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("%w: a cutoff and a limit of 1..1000 are required", resource.ErrInvalidResource)
	}
	// Capability names are identifiers stored as a JSON array, so the quoted
	// name matches that element only.
	offers := `%` + `"` + agentv1.CapabilitySystemPackages + `"` + `%`
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT h.workspace_id, h.id FROM managed_hosts h
		LEFT JOIN managed_host_inventories i ON i.host_id = h.id
		WHERE h.desired_presence = ? AND h.deletion_timestamp IS NULL AND h.access_profile_id <> ''
		AND EXISTS (SELECT 1 FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id AND a.revoked_at IS NULL
			WHERE b.host_id = h.id AND b.workspace_id = h.workspace_id AND a.capabilities LIKE ?)
		AND (i.host_id IS NULL OR i.collected_at_ns <= ?)
		AND NOT EXISTS (SELECT 1 FROM operation_targets t JOIN operations o ON o.id = t.operation_id
			WHERE t.host_id = h.id AND o.workspace_id = h.workspace_id AND o.task_name = ?
			AND o.actor_user_id = 0 AND o.actor_token_id = 0
			AND (o.state IN (?, ?, ?, ?) OR o.created_at > ?))
		AND (h.workspace_id > ? OR (h.workspace_id = ? AND h.id > ?))
		ORDER BY h.workspace_id, h.id LIMIT ?`),
		string(resource.PresenceManaged), offers, cutoff.UnixNano(), agentv1.CapabilitySystemPackages,
		string(resource.OperationPendingApproval), string(resource.OperationQueued), string(resource.OperationRunning),
		string(resource.OperationCancelRequested), sqldialect.Time(cutoff),
		after.WorkspaceID, after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list Hosts due for packages: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list Hosts due for packages") }()
	var due []resource.FactsDueHost
	for rows.Next() {
		host := resource.FactsDueHost{AgentBound: true}
		var id string
		if err := rows.Scan(&host.WorkspaceID, &id); err != nil {
			return nil, fmt.Errorf("scan Host due for packages: %w", err)
		}
		host.ID = resource.ID(id)
		due = append(due, host)
	}
	return due, rows.Err()
}
