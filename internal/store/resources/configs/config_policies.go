package configs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const (
	configPolicyColumns         = `id,workspace_id,name,latest_revision,created_at,created_by`
	configPolicyRevisionColumns = `workspace_id,policy_id,number,mode,document,sha256,created_at,created_by`
)

func (s *Store) CreateConfigPolicy(ctx context.Context, policy *resource.ConfigPolicy, first *resource.ConfigPolicyRevision) error {
	if policy == nil || first == nil || policy.ID.Validate() != nil || policy.WorkspaceID <= 0 ||
		first.PolicyID != policy.ID || first.WorkspaceID != policy.WorkspaceID || first.Number != 1 || policy.LatestRevision != 1 {
		return fmt.Errorf("%w: invalid config policy", resource.ErrInvalidResource)
	}
	return s.inTx(ctx, "config policy creation", func(ctx context.Context, tx *sql.Tx) error {
		// The workspace row is held until commit, so that concurrent creations
		// cannot pass the limit together.
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE workspaces SET id=id WHERE id=?`), policy.WorkspaceID)
		if err != nil {
			return fmt.Errorf("lock workspace: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrInvalidResource); err != nil {
			return err
		}
		var count int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_policies WHERE workspace_id=?`), policy.WorkspaceID).Scan(&count); err != nil {
			return fmt.Errorf("count config policies: %w", err)
		}
		if count >= resource.MaxConfigPolicies {
			return resource.ErrConfigPolicyLimit
		}
		// #nosec G202 -- configPolicyColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_policies(`+configPolicyColumns+`) VALUES(?,?,?,?,?,?)`),
			string(policy.ID), policy.WorkspaceID, policy.Name, policy.LatestRevision,
			sqldialect.Time(policy.CreatedAt), policy.CreatedBy); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert config policy: %w", err)
		}
		if err := s.insertConfigPolicyRevision(ctx, tx, first); err != nil {
			return err
		}
		return s.auditConfigPolicy(ctx, tx, domain.AuditConfigPolicyCreated, policy.Name, first)
	})
}

func (s *Store) PublishConfigPolicyRevision(ctx context.Context, revision *resource.ConfigPolicyRevision) error {
	if revision == nil || revision.PolicyID.Validate() != nil || revision.Number < 2 {
		return fmt.Errorf("%w: invalid config policy revision", resource.ErrInvalidResource)
	}
	return s.inTx(ctx, "config policy publish", func(ctx context.Context, tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, s.bind(`UPDATE config_policies SET latest_revision=? WHERE workspace_id=? AND id=? AND latest_revision=? RETURNING name`),
			revision.Number, revision.WorkspaceID, string(revision.PolicyID), revision.Number-1).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			var found int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM config_policies WHERE workspace_id=? AND id=?`),
				revision.WorkspaceID, string(revision.PolicyID)).Scan(&found); err != nil {
				return fmt.Errorf("read config policy: %w", err)
			}
			if found == 0 {
				return resource.ErrConfigPolicyNotFound
			}
			return resource.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("update config policy: %w", err)
		}
		if err := s.insertConfigPolicyRevision(ctx, tx, revision); err != nil {
			return err
		}
		return s.auditConfigPolicy(ctx, tx, domain.AuditConfigPolicyPublished, name, revision)
	})
}

func (s *Store) DeleteConfigPolicy(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expected uint64) error {
	return s.inTx(ctx, "config policy delete", func(ctx context.Context, tx *sql.Tx) error {
		// Holds the row until commit, so that no revision is published meanwhile.
		last := resource.ConfigPolicyRevision{WorkspaceID: workspaceID, PolicyID: id}
		var name string
		err := tx.QueryRowContext(ctx, s.bind(`UPDATE config_policies SET latest_revision=latest_revision WHERE workspace_id=? AND id=? RETURNING name,latest_revision`),
			workspaceID, string(id)).Scan(&name, &last.Number)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrConfigPolicyNotFound
		}
		if err != nil {
			return fmt.Errorf("lock config policy: %w", err)
		}
		if last.Number != expected {
			return resource.ErrConflict
		}
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT sha256 FROM config_policy_revisions WHERE workspace_id=? AND policy_id=? AND number=?`),
			workspaceID, string(id), last.Number).Scan(&last.SHA256); err != nil {
			return fmt.Errorf("read config policy revision: %w", err)
		}
		// The revisions go with it (ON DELETE CASCADE).
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_policies WHERE workspace_id=? AND id=?`), workspaceID, string(id)); err != nil {
			return fmt.Errorf("delete config policy: %w", err)
		}
		return s.auditConfigPolicy(ctx, tx, domain.AuditConfigPolicyDeleted, name, &last)
	})
}

func (s *Store) insertConfigPolicyRevision(ctx context.Context, tx *sql.Tx, revision *resource.ConfigPolicyRevision) error {
	// #nosec G202 -- configPolicyRevisionColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_policy_revisions(`+configPolicyRevisionColumns+`) VALUES(?,?,?,?,?,?,?,?)`),
		revision.WorkspaceID, string(revision.PolicyID), revision.Number, revision.Mode, string(revision.Document), revision.SHA256,
		sqldialect.Time(revision.CreatedAt), revision.CreatedBy); err != nil {
		return fmt.Errorf("insert config policy revision: %w", err)
	}
	return nil
}

// auditConfigPolicy records the name, revision and digest, not the rules.
func (s *Store) auditConfigPolicy(ctx context.Context, tx *sql.Tx, action, name string, revision *resource.ConfigPolicyRevision) error {
	return s.audit(ctx, tx, revision.WorkspaceID, action, domain.AuditTargetConfigPolicy, string(revision.PolicyID), map[string]string{
		"name": name, "revision": strconv.FormatUint(revision.Number, 10), "checksum": revision.SHA256})
}

func (s *Store) GetConfigPolicy(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.ConfigPolicy, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	found, err := s.queryConfigPolicies(ctx, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigPolicyNotFound
	}
	return &found[0], nil
}

func (s *Store) ListConfigPolicies(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.ConfigPolicy, error) {
	return s.queryConfigPolicies(ctx, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

func (s *Store) queryConfigPolicies(ctx context.Context, where string, args ...any) ([]resource.ConfigPolicy, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+configPolicyColumns+` FROM config_policies WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query config policies: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query config policies") }()
	found := []resource.ConfigPolicy{}
	for rows.Next() {
		var item resource.ConfigPolicy
		var created string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.LatestRevision, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read config policy: %w", err)
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config policies: %w", err)
	}
	return found, nil
}

func (s *Store) GetConfigPolicyRevision(ctx context.Context, workspaceID domain.WorkspaceID, policyID resource.ID, number uint64) (*resource.ConfigPolicyRevision, error) {
	found, err := s.queryConfigPolicyRevisions(ctx, `workspace_id=? AND policy_id=? AND number=?`, workspaceID, string(policyID), number)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrConfigPolicyRevisionNotFound
	}
	return &found[0], nil
}

func (s *Store) ListConfigPolicyRevisions(ctx context.Context, workspaceID domain.WorkspaceID, policyID resource.ID, after uint64, limit int) ([]resource.ConfigPolicyRevision, error) {
	return s.queryConfigPolicyRevisions(ctx, `workspace_id=? AND policy_id=? AND number>? ORDER BY number LIMIT ?`,
		workspaceID, string(policyID), after, resource.PageLimit(limit))
}

func (s *Store) queryConfigPolicyRevisions(ctx context.Context, where string, args ...any) ([]resource.ConfigPolicyRevision, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+configPolicyRevisionColumns+` FROM config_policy_revisions WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query config policy revisions: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query config policy revisions") }()
	found := []resource.ConfigPolicyRevision{}
	for rows.Next() {
		var item resource.ConfigPolicyRevision
		var document, created string
		if err := rows.Scan(&item.WorkspaceID, &item.PolicyID, &item.Number, &item.Mode, &document, &item.SHA256, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read config policy revision: %w", err)
		}
		item.Document = []byte(document)
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config policy revisions: %w", err)
	}
	return found, nil
}
