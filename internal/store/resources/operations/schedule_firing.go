package operations

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

func (s *Store) ListScheduleKeys(ctx context.Context, after resource.ScheduleKey, limit int) ([]resource.ScheduleKey, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT workspace_id,id FROM schedules
		WHERE next_fire_at IS NOT NULL AND enabled=? AND (workspace_id>? OR (workspace_id=? AND id>?))
		ORDER BY workspace_id,id LIMIT ?`),
		s.dialect.Bool(true), after.WorkspaceID, after.WorkspaceID, string(after.ID), resource.PageLimit(limit))
	if err != nil {
		return nil, fmt.Errorf("list schedule keys: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list schedule keys") }()
	var keys []resource.ScheduleKey
	for rows.Next() {
		var key resource.ScheduleKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("read schedule key: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedule keys: %w", err)
	}
	return keys, nil
}

func (s *Store) ScheduleHasUnfinishedOperation(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM operations
		WHERE workspace_id=? AND schedule_id=? AND schedule_id<>'' AND state IN (?,?,?,?)`), workspaceID, string(id),
		string(resource.OperationPendingApproval), string(resource.OperationQueued), string(resource.OperationRunning),
		string(resource.OperationCancelRequested)).Scan(&count); err != nil {
		return false, fmt.Errorf("read Operations of a schedule: %w", err)
	}
	return count > 0, nil
}

// CommitFiring advances or suspends a schedule and writes what came of it in
// one transaction. The conditions on revision and next_fire_at let a
// concurrent disable, change or delete win, and let only one replica handle a
// scheduled time; the unique index on the Operation backs that up. A
// suspension is a new revision, so a write made from an earlier read cannot
// undo it.
func (s *Store) CommitFiring(ctx context.Context, schedule *resource.Schedule, commit resource.FiringCommit) error {
	if schedule == nil || schedule.Status.NextFireAt == nil || (commit.Operation != nil) != (commit.Firing.Outcome == resource.FiringFired) ||
		(commit.Next == nil) != (commit.Firing.Outcome == resource.FiringSuspended) {
		return fmt.Errorf("%w: invalid schedule firing", resource.ErrInvalidResource)
	}
	var sealed sealedOperation
	if commit.Operation != nil {
		var err error
		if sealed, err = s.sealOperation(ctx, commit.Operation); err != nil {
			return err
		}
	}
	last, err := encodeJSON(commit.Firing)
	if err != nil {
		return err
	}
	return s.inTx(ctx, "schedule firing", func(ctx context.Context, tx *sql.Tx) error {
		revision := schedule.Revision
		var result sql.Result
		if commit.Next != nil {
			result, err = tx.ExecContext(ctx, s.bind(`UPDATE schedules SET next_fire_at=?,last_firing=?
			WHERE workspace_id=? AND id=? AND revision=? AND next_fire_at=?`),
				sqldialect.Time(*commit.Next), last, schedule.WorkspaceID, string(schedule.ID), schedule.Revision, sqldialect.Time(*schedule.Status.NextFireAt))
		} else {
			revision++
			result, err = tx.ExecContext(ctx, s.bind(`UPDATE schedules SET next_fire_at=NULL,last_firing=?,enabled=?,suspended_reason=?,revision=?,updated_at=?
			WHERE workspace_id=? AND id=? AND revision=? AND next_fire_at=?`),
				last, s.dialect.Bool(false), commit.Firing.Reason, revision, sqldialect.Time(commit.At),
				schedule.WorkspaceID, string(schedule.ID), schedule.Revision, sqldialect.Time(*schedule.Status.NextFireAt))
		}
		if err != nil {
			return fmt.Errorf("advance schedule: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if commit.Operation != nil {
			if err := s.insertFired(ctx, tx, commit, sealed); err != nil {
				return err
			}
		}

		return s.auditFiring(ctx, tx, schedule, commit, revision)
	})
}

// auditFiring records what kept a schedule from starting an Operation.
func (s *Store) auditFiring(ctx context.Context, tx *sql.Tx, schedule *resource.Schedule, commit resource.FiringCommit, revision uint64) error {
	record := func(action string, details map[string]string) error {
		details["name"], details["revision"] = schedule.Name, strconv.FormatUint(revision, 10)
		return s.audit(ctx, tx, schedule.WorkspaceID, action, domain.AuditTargetSchedule, string(schedule.ID), details)
	}
	if commit.Missed > 0 {
		details := map[string]string{"first": sqldialect.Time(*schedule.Status.NextFireAt), "count": strconv.Itoa(commit.Missed)}
		if commit.MissedMore {
			details["more"] = "true"
		}
		if err := record(domain.AuditScheduleMissed, details); err != nil {
			return err
		}
	}
	action := map[resource.FiringOutcome]string{resource.FiringSkipped: domain.AuditScheduleSkipped,
		resource.FiringRefused: domain.AuditScheduleRefused, resource.FiringSuspended: domain.AuditScheduleSuspended}[commit.Firing.Outcome]
	if action != "" {
		if err := record(action, map[string]string{"reason": commit.Firing.Reason, "scheduled_for": sqldialect.Time(commit.Firing.ScheduledFor)}); err != nil {
			return err
		}
	}
	return nil
}

// insertFired writes the Operation a schedule started.
func (s *Store) insertFired(ctx context.Context, tx *sql.Tx, commit resource.FiringCommit, sealed sealedOperation) error {
	if err := s.lockTargets(ctx, tx, commit.Operation); err != nil {
		return err
	}
	return s.insertOperation(domain.WithAuditActor(ctx, commit.OperationActor), tx, commit.Operation, sealed)
}
