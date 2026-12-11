package resources

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// groupLockClass namespaces the advisory lock for Host Group writes ("GR").
const groupLockClass = 0x4752

type rowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// queryHostGroups reads the groups that match where, with their includes, in
// one statement so that a concurrent write cannot tear a group apart.
func (s *Store) queryHostGroups(ctx context.Context, q rowsQueryer, where string, args ...any) ([]resource.HostGroup, error) {
	// #nosec G202 -- where is one of the constant clauses below; values are bound.
	rows, err := q.QueryContext(ctx, s.bind(`SELECT g.id,g.workspace_id,g.name,g.description,g.selector,g.revision,g.created_at,g.updated_at,g.created_by,i.included_id
		FROM (SELECT * FROM host_groups WHERE `+where+`) g
		LEFT JOIN host_group_includes i ON i.group_id=g.id ORDER BY g.id, i.included_id`), args...)
	if err != nil {
		return nil, fmt.Errorf("query Host Groups: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query Host Groups") }()
	groups := []resource.HostGroup{}
	for rows.Next() {
		var g resource.HostGroup
		var created, updated string
		var included sql.NullString
		if err := rows.Scan(&g.ID, &g.WorkspaceID, &g.Name, &g.Description, &g.Selector, &g.Revision, &created, &updated, &g.CreatedBy, &included); err != nil {
			return nil, fmt.Errorf("read Host Group: %w", err)
		}
		if len(groups) == 0 || groups[len(groups)-1].ID != g.ID {
			if g.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
				return nil, err
			}
			if g.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
				return nil, err
			}
			g.Includes = []resource.ID{}
			groups = append(groups, g)
		}
		if included.Valid {
			last := &groups[len(groups)-1]
			last.Includes = append(last.Includes, resource.ID(included.String))
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Host Groups: %w", err)
	}
	return groups, nil
}

func (s *Store) GetHostGroup(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.HostGroup, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	groups, err := s.queryHostGroups(ctx, s.db, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return nil, resource.ErrHostGroupNotFound
	}
	return &groups[0], nil
}

func (s *Store) ListHostGroups(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.HostGroup, error) {
	return s.queryHostGroups(ctx, s.db, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

// writeHostGroups runs change with every group of the workspace, holding the
// workspace's group write lock until commit. SQLite has one connection, which
// serializes writers by itself.
func (s *Store) writeHostGroups(ctx context.Context, workspaceID domain.WorkspaceID, change func(*sql.Tx, map[resource.ID]resource.HostGroup) error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Host Group write: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "Host Group write")
	if s.dialect == sqldialect.PostgreSQL {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, groupLockClass, workspaceID); err != nil {
			return fmt.Errorf("lock Host Groups: %w", err)
		}
	}
	list, err := s.queryHostGroups(ctx, tx, `workspace_id=?`, workspaceID)
	if err != nil {
		return err
	}
	groups := make(map[resource.ID]resource.HostGroup, len(list))
	for _, group := range list {
		groups[group.ID] = group
	}
	if err := change(tx, groups); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateHostGroup(ctx context.Context, group *resource.HostGroup, includes []string) error {
	if group == nil || group.ID.Validate() != nil || group.WorkspaceID <= 0 {
		return fmt.Errorf("%w: invalid Host Group", resource.ErrInvalidResource)
	}
	return s.writeHostGroups(ctx, group.WorkspaceID, func(tx *sql.Tx, groups map[resource.ID]resource.HostGroup) error {
		if len(groups) >= resource.MaxHostGroups {
			return fmt.Errorf("%w: a workspace holds at most %d groups", domain.ErrInvalidInput, resource.MaxHostGroups)
		}
		for _, existing := range groups {
			if existing.Name == group.Name {
				return resource.ErrAlreadyExists
			}
		}
		ids, err := resource.ResolveGroupIncludes(includes, groups)
		if err != nil {
			return err
		}
		group.Includes = ids
		groups[group.ID] = *group
		if err := resource.CheckHostGroups(groups); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO host_groups(id,workspace_id,name,description,selector,revision,created_at,updated_at,created_by) VALUES(?,?,?,?,?,?,?,?,?)`),
			string(group.ID), group.WorkspaceID, group.Name, group.Description, group.Selector, group.Revision,
			sqldialect.Time(group.CreatedAt), sqldialect.Time(group.UpdatedAt), group.CreatedBy); err != nil {
			return fmt.Errorf("insert Host Group: %w", err)
		}
		if err := s.insertGroupIncludes(ctx, tx, *group); err != nil {
			return err
		}
		return s.auditHostGroup(ctx, tx, domain.AuditHostGroupCreated, *group)
	})
}

func (s *Store) UpdateHostGroup(ctx context.Context, cmd resource.UpdateHostGroupCommand) (*resource.HostGroup, error) {
	workspaceID, id, expected, spec, now := cmd.WorkspaceID, cmd.ID, cmd.ExpectedRevision, cmd.Spec, cmd.Now
	var updated resource.HostGroup
	err := s.writeHostGroups(ctx, workspaceID, func(tx *sql.Tx, groups map[resource.ID]resource.HostGroup) error {
		group, ok := groups[id]
		if !ok {
			return resource.ErrHostGroupNotFound
		}
		if group.Revision != expected {
			return resource.ErrConflict
		}
		if err := group.Define(spec); err != nil {
			return err
		}
		ids, err := resource.ResolveGroupIncludes(spec.Includes, groups)
		if err != nil {
			return err
		}
		group.Includes, group.Revision, group.UpdatedAt = ids, expected+1, now.UTC()
		groups[id] = group
		if err := resource.CheckHostGroups(groups); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE host_groups SET description=?,selector=?,revision=?,updated_at=? WHERE workspace_id=? AND id=? AND revision=?`),
			group.Description, group.Selector, group.Revision, sqldialect.Time(group.UpdatedAt), workspaceID, string(id), expected)
		if err != nil {
			return fmt.Errorf("update Host Group: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM host_group_includes WHERE group_id=?`), string(id)); err != nil {
			return fmt.Errorf("replace Host Group includes: %w", err)
		}
		if err := s.insertGroupIncludes(ctx, tx, group); err != nil {
			return err
		}
		updated = group
		return s.auditHostGroup(ctx, tx, domain.AuditHostGroupUpdated, group)
	})
	if err != nil {
		return nil, err
	}
	return &updated, nil
}

func (s *Store) DeleteHostGroup(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expected uint64) error {
	return s.writeHostGroups(ctx, workspaceID, func(tx *sql.Tx, groups map[resource.ID]resource.HostGroup) error {
		group, ok := groups[id]
		if !ok {
			return resource.ErrHostGroupNotFound
		}
		if group.Revision != expected {
			return resource.ErrConflict
		}
		for _, other := range groups {
			if slices.Contains(other.Includes, id) {
				return resource.ErrHostGroupInUse
			}
		}
		result, err := tx.ExecContext(ctx, s.bind(`DELETE FROM host_groups WHERE workspace_id=? AND id=? AND revision=?`), workspaceID, string(id), expected)
		if err != nil {
			return fmt.Errorf("delete Host Group: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		return s.auditHostGroup(ctx, tx, domain.AuditHostGroupDeleted, group)
	})
}

func (s *Store) insertGroupIncludes(ctx context.Context, tx *sql.Tx, group resource.HostGroup) error {
	for _, included := range group.Includes {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO host_group_includes(workspace_id,group_id,included_id) VALUES(?,?,?)`),
			group.WorkspaceID, string(group.ID), string(included)); err != nil {
			return fmt.Errorf("insert Host Group include: %w", err)
		}
	}
	return nil
}

// auditHostGroup records the name, revision and a checksum of the definition.
func (s *Store) auditHostGroup(ctx context.Context, tx *sql.Tx, action string, group resource.HostGroup) error {
	document, err := encodeJSON(groupDefinition{group.Description, group.Selector, group.Includes})
	if err != nil {
		return err
	}
	sum := sha256.Sum256([]byte(document))
	return s.audit(ctx, tx, group.WorkspaceID, action, domain.AuditTargetHostGroup, string(group.ID), map[string]string{
		"name": group.Name, "revision": strconv.FormatUint(group.Revision, 10), "checksum": hex.EncodeToString(sum[:])})
}

type groupDefinition struct {
	Description string        `json:"description"`
	Selector    string        `json:"selector"`
	Includes    []resource.ID `json:"includes"`
}

var _ resource.HostGroupRepository = (*Store)(nil)
