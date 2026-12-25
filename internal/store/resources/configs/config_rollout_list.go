package configs

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// ConfigRolloutListQuery is the query of ListConfigRollouts. The page starts at
// the cursor in config_rollouts_workspace or config_rollouts_state.
func ConfigRolloutListQuery(filter resource.ConfigRolloutListFilter) (string, []any, error) {
	query := `SELECT r.id,r.assignment_id,r.plan_id,r.state,r.reason,r.released_batch,r.total_failures,r.canary_size,
		r.actor_user_id,r.actor_token_id,r.approval,r.two_stages,r.second_approval,r.created_at,r.updated_at,r.expires_at,
		(SELECT COUNT(*) FROM config_rollout_hosts h WHERE h.rollout_id=r.id)
		FROM config_rollouts r WHERE r.workspace_id=?`
	args := []any{filter.WorkspaceID}
	if filter.State != "" {
		query += ` AND r.state=?`
		args = append(args, string(filter.State))
	}
	if filter.After != "" {
		created, id, err := resource.ParseOperationCursor(filter.After)
		if err != nil {
			return "", nil, err
		}
		query += ` AND (r.created_at,r.id)<(?,?)`
		args = append(args, created, string(id))
	}
	return query + ` ORDER BY r.created_at DESC,r.id DESC LIMIT ?`, append(args, resource.PageLimit(filter.Limit)), nil
}

// ListConfigRollouts returns one keyset page of rollout summaries, newest
// first. It reads no Host's target, items or result.
func (s *Store) ListConfigRollouts(ctx context.Context, filter resource.ConfigRolloutListFilter) ([]resource.ConfigRolloutSummary, error) {
	if filter.WorkspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", resource.ErrInvalidResource)
	}
	query, args, err := ConfigRolloutListQuery(filter)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list config rollouts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	summaries := make([]resource.ConfigRolloutSummary, 0)
	for rows.Next() {
		var summary resource.ConfigRolloutSummary
		var approval, second, created, updated, expires string
		var twoStages int
		if err := rows.Scan(&summary.ID, &summary.AssignmentID, &summary.PlanID, &summary.State, &summary.Reason,
			&summary.ReleasedBatch, &summary.TotalFailures, &summary.CanarySize, &summary.Actor.UserID, &summary.Actor.APITokenID,
			&approval, &twoStages, &second, &created, &updated, &expires, &summary.Hosts); err != nil {
			return nil, fmt.Errorf("read config rollout summary: %w", err)
		}
		summary.TwoStages = twoStages != 0
		if err := decodeJSON(approval, &summary.Approval); err != nil {
			return nil, err
		}
		if err := decodeJSON(second, &summary.SecondApproval); err != nil {
			return nil, err
		}
		if summary.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		if summary.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
			return nil, err
		}
		if summary.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
			return nil, err
		}
		summary.Cursor = resource.OperationCursor(created, summary.ID)
		summaries = append(summaries, summary)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config rollouts: %w", err)
	}
	return summaries, nil
}
