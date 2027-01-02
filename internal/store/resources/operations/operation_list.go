package operations

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// ListOperations returns one keyset page of Operation summaries, newest first.
// It uses the (workspace_id, created_at DESC, id DESC) index and never reads
// target output. The encrypted spec is opened for commands alone: other specs
// can be large and have nothing to name the run by.
func (s *Store) ListOperations(ctx context.Context, filter resource.OperationListFilter) ([]resource.OperationSummary, error) {
	if filter.WorkspaceID <= 0 {
		return nil, fmt.Errorf("%w: workspace ID must be positive", resource.ErrInvalidResource)
	}
	query := `SELECT o.id, o.task_name, o.state, o.actor_user_id, o.actor_token_id, o.cancel_asked, o.created_at, o.started_at, o.finished_at, o.schedule_id, o.scheduled_for,
			CASE WHEN o.task_name = ? THEN o.spec_encrypted ELSE '' END, COALESCE((SELECT u.username FROM users u WHERE u.id = o.actor_user_id), ''),
			COALESCE((SELECT a.decision FROM operation_approvals a WHERE a.operation_id = o.id), ''), o.requested
		FROM operations o WHERE o.workspace_id = ?`
	args := []any{resource.TaskExecRun, filter.WorkspaceID}
	if len(filter.States) > 0 {
		query += ` AND o.state IN (?` + strings.Repeat(",?", len(filter.States)-1) + `)`
		for _, state := range filter.States {
			args = append(args, string(state))
		}
	}
	if filter.HostID != "" {
		query += ` AND EXISTS (SELECT 1 FROM operation_targets t WHERE t.operation_id = o.id AND t.host_id = ?)`
		args = append(args, string(filter.HostID))
	}
	if filter.RetryOf != "" {
		query += ` AND o.retry_of = ?`
		args = append(args, string(filter.RetryOf))
	}
	if filter.Environments != nil {
		query, args = withinEnvironments(query, args, filter)
	}
	if !filter.CreatedAfter.IsZero() {
		query += ` AND o.created_at >= ?`
		args = append(args, sqldialect.Time(filter.CreatedAfter))
	}
	if !filter.CreatedBefore.IsZero() {
		query += ` AND o.created_at < ?`
		args = append(args, sqldialect.Time(filter.CreatedBefore))
	}
	if filter.After != "" {
		created, id, err := resource.ParseOperationCursor(filter.After)
		if err != nil {
			return nil, err
		}
		query += ` AND (o.created_at < ? OR (o.created_at = ? AND o.id < ?))`
		args = append(args, created, created, string(id))
	}
	query += ` ORDER BY o.created_at DESC, o.id DESC LIMIT ?`
	args = append(args, resource.PageLimit(filter.Limit))

	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list Operations: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query list operations") }()
	summaries := make([]resource.OperationSummary, 0)
	index := map[resource.ID]int{}
	var specs []string
	for rows.Next() {
		var summary resource.OperationSummary
		var state, created, scheduledFor, spec string
		var started, finished sql.NullString
		if err := rows.Scan(&summary.ID, &summary.Task, &state, &summary.CreatedBy.UserID, &summary.CreatedBy.APITokenID,
			&summary.CancelAsked, &created, &started, &finished, &summary.ScheduleID, &scheduledFor,
			&spec, &summary.CreatedByUsername, &summary.ApprovalDecision, &summary.Requested); err != nil {
			return nil, fmt.Errorf("read Operation summary: %w", err)
		}
		if summary.ScheduledFor, err = parseScheduledFor(scheduledFor); err != nil {
			return nil, err
		}
		summary.State = resource.OperationState(state)
		if summary.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, fmt.Errorf("parse Operation creation time: %w", err)
		}
		if summary.StartedAt, err = sqldialect.ParseNullTime(started); err != nil {
			return nil, err
		}
		if summary.FinishedAt, err = sqldialect.ParseNullTime(finished); err != nil {
			return nil, err
		}
		summary.Cursor = resource.OperationCursor(created, summary.ID)
		summary.Targets = map[resource.TargetState]int{}
		index[summary.ID] = len(summaries)
		summaries, specs = append(summaries, summary), append(specs, spec)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate Operations: %w", err)
	}
	if len(summaries) == 0 {
		return summaries, nil
	}
	s.nameSummaries(ctx, filter.WorkspaceID, summaries, specs)
	if filter.HostEnvironments {
		if err := s.placeTargets(ctx, filter.WorkspaceID, summaries, index); err != nil {
			return nil, err
		}
	}
	return summaries, s.countTargets(ctx, summaries, index)
}

// withinEnvironments keeps the Operations that have targets, all of them on
// Hosts that exist and are in filter.Environments now. A deleted Host and one
// without an environment both read as NULL and hide the Operation.
//
// The candidates come from the listed environments' Hosts and are MATERIALIZED
// on purpose: otherwise PostgreSQL walks the workspace's Operations by date
// and checks each one, which is slow when most of them are elsewhere.
func withinEnvironments(query string, args []any, filter resource.OperationListFilter) (string, []any) {
	if len(filter.Environments) == 0 {
		return query + ` AND 1 = 0`, args
	}
	listed := `(?` + strings.Repeat(",?", len(filter.Environments)-1) + `)`
	query += ` AND o.id IN (
		WITH candidates AS MATERIALIZED (
			SELECT DISTINCT t.operation_id FROM managed_hosts h JOIN operation_targets t ON t.host_id = h.id
			WHERE h.workspace_id = ? AND h.environment_id IN ` + listed + `)
		SELECT c.operation_id FROM candidates c WHERE NOT EXISTS (
			SELECT 1 FROM operation_targets t LEFT JOIN managed_hosts h ON h.id = t.host_id AND h.workspace_id = ?
			WHERE t.operation_id = c.operation_id
				AND (h.environment_id IS NULL OR h.environment_id NOT IN ` + listed + `)))`
	for range 2 {
		args = append(args, filter.WorkspaceID)
		for _, id := range filter.Environments {
			args = append(args, id)
		}
	}
	return query, args
}

func (s *Store) countTargets(ctx context.Context, summaries []resource.OperationSummary, index map[resource.ID]int) error {
	args := make([]any, len(summaries))
	for i, summary := range summaries {
		args[i] = string(summary.ID)
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(summaries)), ",")
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT operation_id, state, COUNT(*) FROM operation_targets
		WHERE operation_id IN (`+placeholders+`) GROUP BY operation_id, state`), args...)
	if err != nil {
		return fmt.Errorf("count Operation targets: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query count operation targets") }()
	for rows.Next() {
		var id, state string
		var count int
		if err := rows.Scan(&id, &state, &count); err != nil {
			return fmt.Errorf("read Operation target count: %w", err)
		}
		summaries[index[resource.ID(id)]].Targets[resource.TargetState(state)] = count
	}
	return rows.Err()
}
