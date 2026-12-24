package configs

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// RecordConfigReconciliation implements resource.ConfigReconciliationRepository.
// The plan and its audit event are written by CreateConfigPlan; this row only
// adds the check to the history.
func (s *Store) RecordConfigReconciliation(ctx context.Context, entry *resource.ConfigReconciliation) error {
	if err := entry.Validate(); err != nil {
		return err
	}
	body, err := encodeJSON(entry)
	if err != nil {
		return err
	}
	// A refused check ends as it starts.
	finding, ended := "", ""
	if entry.Outcome == resource.ReconcileRefused {
		finding, ended = resource.FindingRefused, sqldialect.Time(entry.StartedAt)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`INSERT INTO config_reconciliations(id,workspace_id,assignment_id,started_at,body,plan_id,finding,ended_at)
		VALUES(?,?,?,?,?,?,?,?)`), string(entry.ID), entry.WorkspaceID, string(entry.AssignmentID), sqldialect.Time(entry.StartedAt), body,
		string(entry.PlanID), finding, ended); err != nil {
		return fmt.Errorf("insert config reconciliation: %w", err)
	}
	return nil
}

// ListConfigReconciliations implements resource.ConfigReconciliationRepository.
func (s *Store) ListConfigReconciliations(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID, limit int) ([]resource.ConfigReconciliation, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT body FROM config_reconciliations WHERE workspace_id=? AND assignment_id=?
		ORDER BY started_at DESC, id DESC LIMIT ?`), workspaceID, string(assignmentID), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list config reconciliations: %w", err)
	}
	return s.readReconciliations(rows)
}

func (s *Store) readReconciliations(rows *sql.Rows) ([]resource.ConfigReconciliation, error) {
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config reconciliations") }()
	found := []resource.ConfigReconciliation{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("read config reconciliation: %w", err)
		}
		var entry resource.ConfigReconciliation
		if err := decodeJSON(body, &entry); err != nil {
			return nil, err
		}
		found = append(found, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config reconciliations: %w", err)
	}
	return found, nil
}

// ListConfigChecksToSettle implements resource.ConfigFindingRepository.
func (s *Store) ListConfigChecksToSettle(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time, limit int) ([]resource.ConfigReconciliation, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.body FROM config_reconciliations r
		WHERE r.workspace_id=? AND r.finding='' AND r.started_at>=? AND NOT EXISTS (SELECT 1 FROM config_plan_operations po
			JOIN operations o ON o.id=po.operation_id WHERE po.plan_id=r.plan_id AND o.finished_at IS NULL)
		ORDER BY r.started_at,r.id LIMIT ?`), workspaceID, sqldialect.Time(since), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list config checks to settle: %w", err)
	}
	return s.readReconciliations(rows)
}

// RecordConfigFinding implements resource.ConfigFindingRepository. The check
// ended with the last of its Operations; one without any ended as it started.
func (s *Store) RecordConfigFinding(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, finding string) error {
	if finding != resource.FindingClean && finding != resource.FindingFound {
		return fmt.Errorf("%w: unknown finding of a config check", resource.ErrInvalidResource)
	}
	if _, err := s.db.ExecContext(ctx, s.bind(`UPDATE config_reconciliations SET finding=?, ended_at=COALESCE((SELECT MAX(o.finished_at)
			FROM config_plan_operations po JOIN operations o ON o.id=po.operation_id WHERE po.plan_id=config_reconciliations.plan_id), started_at)
		WHERE workspace_id=? AND id=? AND finding='' AND NOT EXISTS (SELECT 1 FROM config_plan_operations po
			JOIN operations o ON o.id=po.operation_id WHERE po.plan_id=config_reconciliations.plan_id AND o.finished_at IS NULL)`),
		finding, workspaceID, string(id)); err != nil {
		return fmt.Errorf("record config finding: %w", err)
	}
	return nil
}

// ListConfigWorkspaces implements resource.ConfigReconciliationRepository.
func (s *Store) ListConfigWorkspaces(ctx context.Context, after domain.WorkspaceID, limit int) ([]domain.WorkspaceID, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT DISTINCT workspace_id FROM config_assignments WHERE workspace_id>? ORDER BY workspace_id LIMIT ?`),
		after, resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list config workspaces: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config workspaces") }()
	var ids []domain.WorkspaceID
	for rows.Next() {
		var id domain.WorkspaceID
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read config workspace: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config workspaces: %w", err)
	}
	return ids, nil
}

// ListConfigAssignmentsDueForCheck implements resource.ConfigReconciliationRepository.
func (s *Store) ListConfigAssignmentsDueForCheck(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
	return s.queryAssignments(ctx, s.db, `workspace_id=? AND mode IN (?,?) AND id>? AND NOT EXISTS (SELECT 1 FROM config_reconciliations r
		WHERE r.workspace_id=config_assignments.workspace_id AND r.assignment_id=config_assignments.id AND r.started_at>?)
		ORDER BY id LIMIT ?`, workspaceID, resource.ModeDetect, resource.ModeEnforce, string(after), sqldialect.Time(cutoff), resource.PageLimit(limit))
}

// ListConfigAssignmentsWithEvents implements resource.ConfigReconciliationRepository.
// An assignment with no check yet has no latest start, so neither comparison
// holds: it is due by its interval instead.
func (s *Store) ListConfigAssignmentsWithEvents(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigAssignment, error) {
	const lastCheck = `(SELECT MAX(r.started_at) FROM config_reconciliations r
		WHERE r.workspace_id=config_assignments.workspace_id AND r.assignment_id=config_assignments.id)`
	return s.queryAssignments(ctx, s.db, `workspace_id=? AND mode IN (?,?) AND id>? AND `+lastCheck+`<=?
		AND (updated_at>`+lastCheck+` OR EXISTS (SELECT 1 FROM config_host_events e
			WHERE e.workspace_id=config_assignments.workspace_id AND e.occurred_at>`+lastCheck+`))
		ORDER BY id LIMIT ?`, workspaceID, resource.ModeDetect, resource.ModeEnforce, string(after), sqldialect.Time(cutoff), resource.PageLimit(limit))
}

// ListConfigHostEvents implements resource.ConfigReconciliationRepository.
func (s *Store) ListConfigHostEvents(ctx context.Context, workspaceID domain.WorkspaceID, since time.Time) ([]resource.ID, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT host_id FROM config_host_events WHERE workspace_id=? AND occurred_at>? ORDER BY host_id`),
		workspaceID, sqldialect.Time(since))
	if err != nil {
		return nil, fmt.Errorf("list config host events: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config host events") }()
	var ids []resource.ID
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("read config host event: %w", err)
		}
		ids = append(ids, resource.ID(id))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config host events: %w", err)
	}
	return ids, nil
}
