package configs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const (
	workflowColumns        = `id,workspace_id,name,latest_version,created_at,created_by`
	workflowVersionColumns = `workspace_id,workflow_id,number,definition_sealed,created_at,created_by`
)

func (s *Store) CreateWorkflow(ctx context.Context, workflow *resource.Workflow, first *resource.WorkflowVersion) error {
	if workflow == nil || first == nil || workflow.ID.Validate() != nil || workflow.WorkspaceID <= 0 ||
		first.WorkflowID != workflow.ID || first.WorkspaceID != workflow.WorkspaceID || first.Number != 1 || workflow.LatestVersion != 1 {
		return fmt.Errorf("%w: invalid workflow", resource.ErrInvalidResource)
	}
	sealed, err := s.sealWorkflowVersion(ctx, first)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "workflow creation", func(ctx context.Context, tx *sql.Tx) error {
		// #nosec G202 -- workflowColumns is a constant.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflows(`+workflowColumns+`) VALUES(?,?,?,?,?,?)`),
			string(workflow.ID), workflow.WorkspaceID, workflow.Name, workflow.LatestVersion,
			sqldialect.Time(workflow.CreatedAt), workflow.CreatedBy); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return resource.ErrAlreadyExists
			}
			return fmt.Errorf("insert workflow: %w", err)
		}
		if err := s.insertWorkflowVersion(ctx, tx, first, sealed); err != nil {
			return err
		}
		return s.auditWorkflow(ctx, tx, domain.AuditWorkflowCreated, workflow.Name, first)
	})
}

func (s *Store) PublishWorkflowVersion(ctx context.Context, version *resource.WorkflowVersion) error {
	if version == nil || version.WorkflowID.Validate() != nil || version.Number < 2 {
		return fmt.Errorf("%w: invalid workflow version", resource.ErrInvalidResource)
	}
	sealed, err := s.sealWorkflowVersion(ctx, version)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "workflow publish", func(ctx context.Context, tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, s.bind(`UPDATE workflows SET latest_version=? WHERE workspace_id=? AND id=? AND latest_version=? RETURNING name`),
			version.Number, version.WorkspaceID, string(version.WorkflowID), version.Number-1).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			var found int
			if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM workflows WHERE workspace_id=? AND id=?`),
				version.WorkspaceID, string(version.WorkflowID)).Scan(&found); err != nil {
				return fmt.Errorf("read workflow: %w", err)
			}
			if found == 0 {
				return resource.ErrWorkflowNotFound
			}
			return resource.ErrConflict
		}
		if err != nil {
			return fmt.Errorf("update workflow: %w", err)
		}
		if err := s.insertWorkflowVersion(ctx, tx, version, sealed); err != nil {
			return err
		}
		return s.auditWorkflow(ctx, tx, domain.AuditWorkflowPublished, name, version)
	})
}

func workflowVersionAAD(workspaceID domain.WorkspaceID, workflowID resource.ID, number uint64) string {
	return dataAAD(columnWorkflow, workspaceID, string(workflowID), strconv.FormatUint(number, 10))
}

func (s *Store) sealWorkflowVersion(ctx context.Context, version *resource.WorkflowVersion) (string, error) {
	sealed, err := s.cipher.Seal(ctx, version.Document, workflowVersionAAD(version.WorkspaceID, version.WorkflowID, version.Number))
	if err != nil {
		return "", fmt.Errorf("encrypt workflow version: %w", err)
	}
	return sealed, nil
}

func (s *Store) insertWorkflowVersion(ctx context.Context, tx *sql.Tx, version *resource.WorkflowVersion, sealed string) error {
	// #nosec G202 -- workflowVersionColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO workflow_versions(`+workflowVersionColumns+`) VALUES(?,?,?,?,?,?)`),
		version.WorkspaceID, string(version.WorkflowID), version.Number, sealed,
		sqldialect.Time(version.CreatedAt), version.CreatedBy); err != nil {
		return fmt.Errorf("insert workflow version: %w", err)
	}
	return nil
}

// auditWorkflow records the name and version, never the document or its
// digest: a hash of a short argument can be guessed.
func (s *Store) auditWorkflow(ctx context.Context, tx *sql.Tx, action, name string, version *resource.WorkflowVersion) error {
	return s.audit(ctx, tx, version.WorkspaceID, action, domain.AuditTargetWorkflow, string(version.WorkflowID), map[string]string{
		"name": name, "version": strconv.FormatUint(version.Number, 10)})
}

func (s *Store) GetWorkflow(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.Workflow, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	found, err := s.queryWorkflows(ctx, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrWorkflowNotFound
	}
	return &found[0], nil
}

func (s *Store) ListWorkflows(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.Workflow, error) {
	return s.queryWorkflows(ctx, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

func (s *Store) queryWorkflows(ctx context.Context, where string, args ...any) ([]resource.Workflow, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+workflowColumns+` FROM workflows WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query workflows: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query workflows") }()
	found := []resource.Workflow{}
	for rows.Next() {
		var item resource.Workflow
		var created string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &item.LatestVersion, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read workflow: %w", err)
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflows: %w", err)
	}
	return found, nil
}

func (s *Store) GetWorkflowVersion(ctx context.Context, workspaceID domain.WorkspaceID, workflowID resource.ID, number uint64) (*resource.WorkflowVersion, error) {
	found, err := s.queryWorkflowVersions(ctx, `workspace_id=? AND workflow_id=? AND number=?`, workspaceID, string(workflowID), number)
	if err != nil {
		return nil, err
	}
	if len(found) == 0 {
		return nil, resource.ErrWorkflowVersionNotFound
	}
	version := &found[0].WorkflowVersion
	document, err := s.cipher.Open(ctx, found[0].sealed, workflowVersionAAD(version.WorkspaceID, version.WorkflowID, version.Number))
	if err != nil {
		return nil, fmt.Errorf("decrypt workflow version: %w", err)
	}
	sum := sha256.Sum256(document)
	version.Document, version.SHA256 = document, hex.EncodeToString(sum[:])
	return version, nil
}

func (s *Store) ListWorkflowVersions(ctx context.Context, workspaceID domain.WorkspaceID, workflowID resource.ID, after uint64, limit int) ([]resource.WorkflowVersion, error) {
	found, err := s.queryWorkflowVersions(ctx, `workspace_id=? AND workflow_id=? AND number>? ORDER BY number LIMIT ?`,
		workspaceID, string(workflowID), after, resource.PageLimit(limit))
	if err != nil {
		return nil, err
	}
	versions := make([]resource.WorkflowVersion, 0, len(found))
	for _, row := range found {
		versions = append(versions, row.WorkflowVersion)
	}
	return versions, nil
}

type sealedWorkflowVersion struct {
	resource.WorkflowVersion
	sealed string
}

func (s *Store) queryWorkflowVersions(ctx context.Context, where string, args ...any) ([]sealedWorkflowVersion, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.core.Reader(ctx).QueryContext(ctx, s.bind(`SELECT `+workflowVersionColumns+` FROM workflow_versions WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query workflow versions: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query workflow versions") }()
	found := []sealedWorkflowVersion{}
	for rows.Next() {
		var item sealedWorkflowVersion
		var created string
		if err := rows.Scan(&item.WorkspaceID, &item.WorkflowID, &item.Number, &item.sealed, &created, &item.CreatedBy); err != nil {
			return nil, fmt.Errorf("read workflow version: %w", err)
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		found = append(found, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workflow versions: %w", err)
	}
	return found, nil
}
