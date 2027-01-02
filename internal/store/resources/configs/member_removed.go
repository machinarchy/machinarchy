package configs

import (
	"cmp"
	"context"
	"database/sql"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const memberRemovedReason = "whoever started it is no longer a member"

// AbortWaitingOf ends the rollouts and workflow runs that a user started or last
// resumed and that wait for their first approval: nothing of them has run. It is
// part of removing a member, in the same transaction (ADR-139 §6). What waits
// later, such as a rollout after its canary, has changed hosts already and stays;
// if it is approved it pauses, and somebody else resumes or aborts it.
func (s *Store) AbortWaitingOf(ctx context.Context, workspaceID domain.WorkspaceID, userID int, now time.Time) error {
	return s.inTx(ctx, "abort waiting work", func(ctx context.Context, tx *sql.Tx) error {
		at := sqldialect.Time(now)
		rollouts, err := s.abortedWork(ctx, tx, `UPDATE config_rollouts SET state=?,reason=?,updated_at=?,version=version+1
			WHERE workspace_id=? AND actor_user_id=? AND state=? AND released_batch=0 AND second_approval='null'
			RETURNING id,assignment_id,plan_id`,
			string(resource.RolloutAborted), memberRemovedReason, at, workspaceID, userID, string(resource.RolloutPendingApproval))
		if err != nil {
			return err
		}
		for _, rollout := range rollouts {
			if err := s.audit(ctx, tx, workspaceID, domain.AuditConfigAssignmentRolloutAborted, domain.AuditTargetAssignment, rollout.target,
				map[string]string{"rollout_id": rollout.id, "plan_id": rollout.detail, "reason": domain.AuditReasonMemberRemoved}); err != nil {
				return err
			}
		}
		runs, err := s.abortedWork(ctx, tx, `UPDATE workflow_runs SET state=?,reason=?,updated_at=?,revision=revision+1
			WHERE workspace_id=? AND actor_user_id=? AND state=?
				AND NOT EXISTS (SELECT 1 FROM workflow_run_results r WHERE r.run_id=workflow_runs.id)
			RETURNING id,workflow_id,''`,
			string(resource.WorkflowRunAborted), memberRemovedReason, at, workspaceID, userID, string(resource.WorkflowRunPendingApproval))
		if err != nil {
			return err
		}
		for _, run := range runs {
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM workflow_run_claims WHERE run_id=?`), run.id); err != nil {
				return fmt.Errorf("release the Hosts of a workflow run: %w", err)
			}
			if err := s.audit(ctx, tx, workspaceID, domain.AuditWorkflowRunAborted, domain.AuditTargetWorkflow, run.target,
				map[string]string{"run_id": run.id, "reason": domain.AuditReasonMemberRemoved}); err != nil {
				return err
			}
		}
		return nil
	})
}

// endedWork is a rollout or workflow run, what it is of, and one more ID.
type endedWork struct{ id, target, detail string }

func (s *Store) abortedWork(ctx context.Context, tx *sql.Tx, query string, args ...any) ([]endedWork, error) {
	rows, err := tx.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("abort waiting work: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "abort waiting work") }()
	var ended []endedWork
	for rows.Next() {
		var work endedWork
		if err := rows.Scan(&work.id, &work.target, &work.detail); err != nil {
			return nil, fmt.Errorf("read ended work: %w", err)
		}
		ended = append(ended, work)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read ended work: %w", err)
	}
	slices.SortFunc(ended, func(a, b endedWork) int { return cmp.Compare(a.id, b.id) })
	return ended, nil
}
