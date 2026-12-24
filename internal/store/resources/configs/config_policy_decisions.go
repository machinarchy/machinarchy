package configs

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

func (s *Store) RecordConfigPolicyDecision(ctx context.Context, decision *resource.ConfigPolicyDecision) error {
	return s.inTx(ctx, "config policy decision", func(ctx context.Context, tx *sql.Tx) error {
		return s.insertConfigPolicyDecision(ctx, tx, decision)
	})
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
