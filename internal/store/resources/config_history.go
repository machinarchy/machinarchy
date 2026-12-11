package resources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// Deleting an assignment or a Configuration copies what provenance needs into
// the history tables. Only the reads here look at them: to everything else a
// deleted plan or revision is gone.

// archiveAssignmentPlans keeps the applied plans of an assignment that is about
// to be deleted. The caller holds the assignment's row.
func (s *Store) archiveAssignmentPlans(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, assignmentID resource.ID) error {
	if s.dialect == sqldialect.PostgreSQL {
		// A workflow run links an apply Operation without holding the
		// assignment; locking its plan makes it wait for this transaction.
		if _, err := tx.ExecContext(ctx, s.bind(`SELECT id FROM config_plans WHERE workspace_id=? AND assignment_id=? FOR UPDATE`),
			workspaceID, string(assignmentID)); err != nil {
			return fmt.Errorf("lock config plans: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_plan_history(id,workspace_id,assignment_id,body,created_at)
		SELECT p.id,p.workspace_id,p.assignment_id,p.body,p.created_at FROM config_plans p
		WHERE p.workspace_id=? AND p.assignment_id=? AND EXISTS (SELECT 1 FROM config_apply_operations a WHERE a.plan_id=p.id)`),
		workspaceID, string(assignmentID)); err != nil {
		return fmt.Errorf("keep applied config plans: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_apply_history(operation_id,plan_id)
		SELECT a.operation_id,a.plan_id FROM config_apply_operations a JOIN config_plans p ON p.id=a.plan_id
		WHERE p.workspace_id=? AND p.assignment_id=?`), workspaceID, string(assignmentID)); err != nil {
		return fmt.Errorf("keep config apply Operations: %w", err)
	}
	return nil
}

// archiveRevisions keeps who published the revisions of a Configuration that is
// about to be deleted.
func (s *Store) archiveRevisions(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, configurationID resource.ID) error {
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO configuration_revision_history(workspace_id,configuration_id,number,sha256,created_at,created_by,source,review)
		SELECT workspace_id,configuration_id,number,sha256,created_at,created_by,source,review FROM configuration_revisions
		WHERE workspace_id=? AND configuration_id=?`), workspaceID, string(configurationID)); err != nil {
		return fmt.Errorf("keep configuration revisions: %w", err)
	}
	return nil
}

// GetRecordedConfigPlan finds a plan, including an applied one whose
// assignment was deleted.
func (s *Store) GetRecordedConfigPlan(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (*resource.ConfigPlan, error) {
	plan, err := s.GetConfigPlan(ctx, workspaceID, id)
	if !errors.Is(err, resource.ErrConfigPlanNotFound) {
		return plan, err
	}
	return s.configPlan(ctx, `SELECT body FROM config_plan_history WHERE workspace_id=? AND id=?`, workspaceID, id)
}

// GetRecordedConfigPlanByApplyOperation finds the plan an Operation applied,
// including one whose assignment was deleted.
func (s *Store) GetRecordedConfigPlanByApplyOperation(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID) (*resource.ConfigPlan, error) {
	plan, err := s.GetConfigPlanByApplyOperation(ctx, workspaceID, operationID)
	if !errors.Is(err, resource.ErrConfigPlanNotFound) {
		return plan, err
	}
	return s.configPlan(ctx, `SELECT p.body FROM config_plan_history p JOIN config_apply_history a ON a.plan_id=p.id
		WHERE p.workspace_id=? AND a.operation_id=?`, workspaceID, operationID)
}

// GetRecordedRevision returns a revision, or for a deleted Configuration what
// was kept of it: everything but the document.
func (s *Store) GetRecordedRevision(ctx context.Context, workspaceID domain.WorkspaceID, configurationID resource.ID, number uint64) (*resource.ConfigurationRevision, error) {
	revision, err := s.GetConfigurationRevision(ctx, workspaceID, configurationID, number)
	if !errors.Is(err, resource.ErrConfigurationRevisionNotFound) {
		return revision, err
	}
	kept := &resource.ConfigurationRevision{WorkspaceID: workspaceID, ConfigurationID: configurationID, Number: number}
	var created, source, review string
	err = s.db.QueryRowContext(ctx, s.bind(`SELECT sha256,created_at,created_by,source,review FROM configuration_revision_history
		WHERE workspace_id=? AND configuration_id=? AND number=?`), workspaceID, string(configurationID), number).
		Scan(&kept.SHA256, &created, &kept.CreatedBy, &source, &review)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrConfigurationRevisionNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read kept configuration revision: %w", err)
	}
	if kept.Source, err = decodeSource(source); err != nil {
		return nil, err
	}
	if kept.Review, err = decodeReview(review); err != nil {
		return nil, err
	}
	if kept.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	return kept, nil
}

// ListConfigApplyHistory returns the Operations of every apply of a plan,
// newest first.
func (s *Store) ListConfigApplyHistory(ctx context.Context, workspaceID domain.WorkspaceID, planID resource.ID, limit int) ([]resource.ID, error) {
	// A plan is in one of the two places, never both.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT a.operation_id AS id,o.created_at AS at FROM config_apply_operations a
		JOIN config_plans p ON p.id=a.plan_id JOIN operations o ON o.id=a.operation_id
		WHERE p.workspace_id=? AND a.plan_id=?
		UNION ALL SELECT h.operation_id,o.created_at FROM config_apply_history h
		JOIN config_plan_history p ON p.id=h.plan_id JOIN operations o ON o.id=h.operation_id
		WHERE p.workspace_id=? AND h.plan_id=?
		ORDER BY at DESC,id DESC LIMIT ?`), workspaceID, string(planID), workspaceID, string(planID), limit)
	if err != nil {
		return nil, fmt.Errorf("list config apply history: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config apply history") }()
	var ids []resource.ID
	for rows.Next() {
		var id, at string
		if err := rows.Scan(&id, &at); err != nil {
			return nil, fmt.Errorf("read config apply Operation: %w", err)
		}
		ids = append(ids, resource.ID(id))
	}
	return ids, rows.Err()
}
