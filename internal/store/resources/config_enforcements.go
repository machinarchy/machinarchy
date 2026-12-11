package resources

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.ConfigEnforcementRepository = (*Store)(nil)

// ListConfigChecksToEnforce implements resource.ConfigEnforcementRepository.
func (s *Store) ListConfigChecksToEnforce(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigReconciliation, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT r.body FROM config_reconciliations r
		JOIN config_assignments a ON a.id=r.assignment_id
		WHERE r.workspace_id=? AND a.mode=? AND r.started_at>=? AND r.id>?
		AND NOT EXISTS (SELECT 1 FROM config_enforcements e WHERE e.reconciliation_id=r.id)
		ORDER BY r.id LIMIT ?`), workspaceID, resource.ModeEnforce, sqldialect.Time(cutoff), string(after), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list config checks to enforce: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config checks to enforce") }()
	found := []resource.ConfigReconciliation{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("read config check: %w", err)
		}
		var entry resource.ConfigReconciliation
		if err := decodeJSON(body, &entry); err != nil {
			return nil, err
		}
		found = append(found, entry)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config checks to enforce: %w", err)
	}
	return found, nil
}

// ListConfigEnforcementAttempts implements resource.ConfigEnforcementRepository.
func (s *Store) ListConfigEnforcementAttempts(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID) ([]resource.ConfigEnforcementAttempt, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT host_id,item_id,assignment_version,attempts,last_attempt_at,suspended_at,suspended_reason
		FROM config_enforcement_attempts WHERE workspace_id=? AND assignment_id=?`), workspaceID, string(assignmentID))
	if err != nil {
		return nil, fmt.Errorf("list config enforcement attempts: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list config enforcement attempts") }()
	found := []resource.ConfigEnforcementAttempt{}
	for rows.Next() {
		attempt := resource.ConfigEnforcementAttempt{AssignmentID: assignmentID}
		var last, suspended string
		if err := rows.Scan(&attempt.HostID, &attempt.ItemID, &attempt.AssignmentVersion, &attempt.Attempts, &last, &suspended, &attempt.SuspendedReason); err != nil {
			return nil, fmt.Errorf("read config enforcement attempt: %w", err)
		}
		if attempt.LastAttemptAt, err = sqldialect.ParseTime(last); err != nil {
			return nil, err
		}
		if suspended != "" {
			if attempt.SuspendedAt, err = sqldialect.ParseTime(suspended); err != nil {
				return nil, err
			}
		}
		found = append(found, attempt)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config enforcement attempts: %w", err)
	}
	return found, nil
}

// RecordConfigEnforcement implements resource.ConfigEnforcementRepository.
func (s *Store) RecordConfigEnforcement(ctx context.Context, record *resource.ConfigEnforcement, attempts []resource.ConfigEnforcementAttempt, cleared []resource.ConfigEnforcementKey) error {
	if err := record.Validate(); err != nil {
		return err
	}
	return s.inTx(ctx, "config enforcement record", func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_enforcements(reconciliation_id,workspace_id,assignment_id,handled_at,outcome,message)
			VALUES(?,?,?,?,?,?) ON CONFLICT(reconciliation_id) DO NOTHING`),
			string(record.ReconciliationID), record.WorkspaceID, string(record.AssignmentID), sqldialect.Time(record.HandledAt), record.Outcome, record.Message)
		if err != nil {
			return fmt.Errorf("insert config enforcement: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		for _, attempt := range attempts {
			if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_enforcement_attempts(assignment_id,host_id,item_id,workspace_id,assignment_version,attempts,last_attempt_at,suspended_at,suspended_reason)
				VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(assignment_id,host_id,item_id) DO UPDATE SET
				assignment_version=excluded.assignment_version, attempts=excluded.attempts, last_attempt_at=excluded.last_attempt_at,
				suspended_at=excluded.suspended_at, suspended_reason=excluded.suspended_reason`),
				string(record.AssignmentID), string(attempt.HostID), attempt.ItemID, record.WorkspaceID, attempt.AssignmentVersion, attempt.Attempts,
				sqldialect.Time(attempt.LastAttemptAt), suspendedTime(attempt.SuspendedAt), attempt.SuspendedReason); err != nil {
				return fmt.Errorf("upsert config enforcement attempt: %w", err)
			}
		}
		for _, key := range cleared {
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_enforcement_attempts WHERE assignment_id=? AND host_id=? AND item_id=?`),
				string(record.AssignmentID), string(key.HostID), key.ItemID); err != nil {
				return fmt.Errorf("clear config enforcement attempt: %w", err)
			}
		}
		return nil
	})
}

// suspendedTime stores the time an item was suspended; empty when it is not.
func suspendedTime(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return sqldialect.Time(at)
}
