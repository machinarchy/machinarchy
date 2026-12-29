package operations

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const (
	runTemplateColumns         = `id,workspace_id,name,description,latest_revision,created_at,created_by`
	runTemplateRevisionColumns = `workspace_id,template_id,number,definition_sealed,created_at,created_by`
)

func (s *Store) CreateRunTemplate(ctx context.Context, template *resource.RunTemplate, first *resource.RunTemplateRevision) error {
	if template == nil || first == nil || template.ID.Validate() != nil || template.WorkspaceID <= 0 ||
		first.TemplateID != template.ID || first.WorkspaceID != template.WorkspaceID || first.Number != 1 || template.LatestRevision != 1 {
		return fmt.Errorf("%w: invalid run template", resource.ErrInvalidResource)
	}
	sealed, err := s.sealRunTemplateRevision(ctx, first)
	if err != nil {
		return err
	}
	return s.core.InTx(ctx, "run template creation", func(ctx context.Context, tx *sql.Tx) error {
		// #nosec G202 -- runTemplateColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO run_templates(`+runTemplateColumns+`) VALUES(?,?,?,?,?,?,?)`),
			string(template.ID), template.WorkspaceID, template.Name, template.Description, template.LatestRevision,
			sqldialect.Time(template.CreatedAt), template.CreatedBy); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert run template: %w", err)
		}
		if err := s.insertRunTemplateRevision(ctx, tx, first, sealed); err != nil {
			return err
		}
		return s.auditRunTemplate(ctx, tx, template.WorkspaceID, domain.AuditRunTemplateCreated, template.ID, template.Name, first.Number)
	})
}

func (s *Store) PublishRunTemplateRevision(ctx context.Context, revision *resource.RunTemplateRevision) error {
	if revision == nil || revision.TemplateID.Validate() != nil || revision.Number < 2 {
		return fmt.Errorf("%w: invalid run template revision", resource.ErrInvalidResource)
	}
	sealed, err := s.sealRunTemplateRevision(ctx, revision)
	if err != nil {
		return err
	}
	return s.core.InTx(ctx, "run template publish", func(ctx context.Context, tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, s.bind(`UPDATE run_templates SET latest_revision=?, description=? WHERE workspace_id=? AND id=? AND latest_revision=? RETURNING name`),
			revision.Number, revision.Spec.Description, revision.WorkspaceID, string(revision.TemplateID), revision.Number-1).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			var found int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM run_templates WHERE workspace_id=? AND id=?`),
				revision.WorkspaceID, string(revision.TemplateID)).Scan(&found); err != nil {
				return fmt.Errorf("read run template: %w", err)
			}
			if found == 0 {
				return resource.ErrRunTemplateNotFound
			}
			return resource.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("update run template: %w", err)
		}
		if err := s.insertRunTemplateRevision(ctx, tx, revision, sealed); err != nil {
			return err
		}
		return s.auditRunTemplate(ctx, tx, revision.WorkspaceID, domain.AuditRunTemplatePublished, revision.TemplateID, name, revision.Number)
	})
}

func (s *Store) DeleteRunTemplate(ctx context.Context, workspaceID domain.WorkspaceID, templateID resource.ID) error {
	return s.core.InTx(ctx, "run template deletion", func(ctx context.Context, tx *sql.Tx) error {
		var name string
		var latest uint64
		err := tx.QueryRowContext(ctx, s.bind(`DELETE FROM run_templates WHERE workspace_id=? AND id=? RETURNING name,latest_revision`),
			workspaceID, string(templateID)).Scan(&name, &latest)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrRunTemplateNotFound
		}
		if err != nil {
			return fmt.Errorf("delete run template: %w", err)
		}
		return s.auditRunTemplate(ctx, tx, workspaceID, domain.AuditRunTemplateDeleted, templateID, name, latest)
	})
}

func runTemplateAAD(workspaceID domain.WorkspaceID, templateID resource.ID, number uint64) string {
	return dataAAD(columnRunTemplate, workspaceID, string(templateID), strconv.FormatUint(number, 10))
}

func (s *Store) sealRunTemplateRevision(ctx context.Context, revision *resource.RunTemplateRevision) (string, error) {
	encoded, err := json.Marshal(revision.Spec)
	if err != nil {
		return "", fmt.Errorf("encode run template revision: %w", err)
	}
	sealed, err := s.cipher.Seal(ctx, encoded, runTemplateAAD(revision.WorkspaceID, revision.TemplateID, revision.Number))
	if err != nil {
		return "", fmt.Errorf("encrypt run template revision: %w", err)
	}
	return sealed, nil
}

func (s *Store) insertRunTemplateRevision(ctx context.Context, tx *sql.Tx, revision *resource.RunTemplateRevision, sealed string) error {
	// #nosec G202 -- runTemplateRevisionColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO run_template_revisions(`+runTemplateRevisionColumns+`) VALUES(?,?,?,?,?,?)`),
		revision.WorkspaceID, string(revision.TemplateID), revision.Number, sealed,
		sqldialect.Time(revision.CreatedAt), revision.CreatedBy); err != nil {
		return fmt.Errorf("insert run template revision: %w", err)
	}
	return nil
}

// auditRunTemplate records the name and revision, never the arguments.
func (s *Store) auditRunTemplate(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, action string,
	id resource.ID, name string, revision uint64) error {
	return s.audit(ctx, tx, workspaceID, action, domain.AuditTargetRunTemplate, string(id),
		map[string]string{"name": name, "revision": strconv.FormatUint(revision, 10)})
}

func (s *Store) GetRunTemplate(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.RunTemplate, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	found, err := s.queryRunTemplates(ctx, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrRunTemplateNotFound
	}
	return &found[0], nil
}

func (s *Store) ListRunTemplates(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.RunTemplate, error) {
	return s.queryRunTemplates(ctx, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

func (s *Store) queryRunTemplates(ctx context.Context, where string, args ...any) ([]resource.RunTemplate, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+runTemplateColumns+` FROM run_templates WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query run templates: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query run templates") }()
	found := []resource.RunTemplate{}
	for rows.Next() {
		var item resource.RunTemplate
		var created string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.Description, &item.LatestRevision, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read run template: %w", err)
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate run templates: %w", err)
	}
	return found, nil
}

func (s *Store) GetRunTemplateRevision(ctx context.Context, workspaceID domain.WorkspaceID, templateID resource.ID, number uint64) (*resource.RunTemplateRevision, error) {
	var revision resource.RunTemplateRevision
	var sealed, created string
	// #nosec G202 -- runTemplateRevisionColumns is a constant.
	err := s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT `+runTemplateRevisionColumns+` FROM run_template_revisions WHERE workspace_id=? AND template_id=? AND number=?`),
		workspaceID, string(templateID), number).Scan(&revision.WorkspaceID, &revision.TemplateID, &revision.Number, &sealed, &created, &revision.CreatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrRunTemplateRevisionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read run template revision: %w", err)
	}
	if revision.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	plain, err := s.cipher.Open(ctx, sealed, runTemplateAAD(revision.WorkspaceID, revision.TemplateID, revision.Number))
	if err != nil {
		return nil, fmt.Errorf("decrypt run template revision: %w", err)
	}
	if err := json.Unmarshal(plain, &revision.Spec); err != nil {
		return nil, fmt.Errorf("decode run template revision: %w", err)
	}
	return &revision, nil
}
