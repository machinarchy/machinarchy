package configs

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ConfigPlanListQuery is the query of ListConfigPlanSummaries. The page starts at
// the cursor in config_plans_workspace or config_plans_assignment.
func ConfigPlanListQuery(filter resource.ConfigPlanListFilter) (string, []any, error) {
	query := `SELECT p.body,p.created_at,EXISTS (SELECT 1 FROM config_apply_operations a WHERE a.plan_id=p.id)
		FROM config_plans p WHERE p.workspace_id=?`
	args := []any{filter.WorkspaceID}
	if filter.AssignmentID != "" {
		query += ` AND p.assignment_id=?`
		args = append(args, string(filter.AssignmentID))
	}
	if filter.After != "" {
		created, id, err := resource.ParseOperationCursor(filter.After)
		if err != nil {
			return "", nil, err
		}
		query += ` AND (p.created_at,p.id)<(?,?)`
		args = append(args, created, string(id))
	}
	return query + ` ORDER BY p.created_at DESC,p.id DESC LIMIT ?`, append(args, resource.PageLimit(filter.Limit)), nil
}

// ListConfigPlanSummaries returns one keyset page of plan summaries, newest
// first. A plan body holds no item content and no results, and the summary
// keeps only counts.
func (s *Store) ListConfigPlanSummaries(ctx context.Context, filter resource.ConfigPlanListFilter) ([]resource.ConfigPlanSummary, error) {
	if filter.WorkspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", resource.ErrInvalidResource)
	}
	query, args, err := ConfigPlanListQuery(filter)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list config plans: %w", err)
	}
	defer func() { _ = rows.Close() }()
	summaries := make([]resource.ConfigPlanSummary, 0)
	for rows.Next() {
		var body, created string
		var applied bool
		if err := rows.Scan(&body, &created, &applied); err != nil {
			return nil, fmt.Errorf("read config plan summary: %w", err)
		}
		var plan resource.ConfigPlan
		if err := decodeJSON(body, &plan); err != nil {
			return nil, err
		}
		summaries = append(summaries, resource.ConfigPlanSummary{ID: plan.ID, AssignmentID: plan.AssignmentID,
			AssignmentVersion: plan.AssignmentVersion, ConfigurationID: plan.ConfigurationID, Revision: plan.Revision,
			DocumentSHA256: plan.DocumentSHA256, CreatedAt: plan.CreatedAt, CreatedBy: plan.CreatedBy,
			Items: len(plan.Items), Hosts: len(plan.Hosts), Applied: applied, Cursor: resource.OperationCursor(created, plan.ID)})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate config plans: %w", err)
	}
	return summaries, nil
}
