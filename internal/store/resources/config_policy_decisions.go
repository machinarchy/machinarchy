package resources

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

func (s *Store) RecordConfigPolicyDecision(ctx context.Context, decision *resource.ConfigPolicyDecision) error {
	return s.inTx(ctx, "config policy decision", func(tx *sql.Tx) error {
		return s.insertConfigPolicyDecision(ctx, tx, decision)
	})
}

// insertConfigPolicyDecision stores a decision unless an identical one is kept,
// audits a new one that blocks and drops the assignment's oldest beyond
// MaxConfigPolicyDecisions. A nil decision stores nothing.
func (s *Store) insertConfigPolicyDecision(ctx context.Context, tx *sql.Tx, decision *resource.ConfigPolicyDecision) error {
	if decision == nil {
		return nil
	}
	if decision.ID.Validate() != nil || decision.AssignmentID.Validate() != nil || decision.WorkspaceID <= 0 {
		return fmt.Errorf("%w: invalid config policy decision", resource.ErrInvalidResource)
	}
	digest, err := decision.Digest()
	if err != nil {
		return err
	}
	body, err := encodeJSON(decision)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_policy_decisions(id,workspace_id,assignment_id,digest,body,created_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT (workspace_id,assignment_id,digest) DO NOTHING`),
		string(decision.ID), decision.WorkspaceID, string(decision.AssignmentID), digest, body, sqldialect.Time(decision.DecidedAt))
	if err != nil {
		return fmt.Errorf("insert config policy decision: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("insert config policy decision: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_policy_decisions WHERE workspace_id=? AND assignment_id=? AND id NOT IN (
		SELECT id FROM config_policy_decisions WHERE workspace_id=? AND assignment_id=? ORDER BY created_at DESC, id DESC LIMIT ?)`),
		decision.WorkspaceID, string(decision.AssignmentID), decision.WorkspaceID, string(decision.AssignmentID), resource.MaxConfigPolicyDecisions); err != nil {
		return fmt.Errorf("prune config policy decisions: %w", err)
	}
	if decision.Outcome != resource.ConfigPolicyBlocked {
		return nil
	}
	details := map[string]string{"decision_id": string(decision.ID), "path": decision.Path,
		"hosts": strconv.Itoa(len(decision.Hosts)), "blocked_hosts": strconv.Itoa(decision.BlockedHosts()), "rules": decision.BrokenRules()}
	if decision.PlanID != "" {
		details["plan_id"] = string(decision.PlanID)
	}
	return s.audit(ctx, tx, decision.WorkspaceID, domain.AuditConfigPolicyBlocked, domain.AuditTargetAssignment, string(decision.AssignmentID), details)
}

func (s *Store) ListConfigPolicyDecisions(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID, limit int) ([]resource.ConfigPolicyDecision, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT body FROM config_policy_decisions WHERE workspace_id=? AND assignment_id=?
		ORDER BY created_at DESC, id DESC LIMIT ?`), workspaceID, string(assignmentID), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("query config policy decisions: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query config policy decisions") }()
	found := []resource.ConfigPolicyDecision{}
	for rows.Next() {
		var body string
		if err := rows.Scan(&body); err != nil {
			return nil, fmt.Errorf("read config policy decision: %w", err)
		}
		var decision resource.ConfigPolicyDecision
		if err := decodeJSON(body, &decision); err != nil {
			return nil, err
		}
		found = append(found, decision)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config policy decisions: %w", err)
	}
	return found, nil
}
