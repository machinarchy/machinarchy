package operations

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// scheduleLockClass namespaces the advisory lock for creating schedules ("SC").
const scheduleLockClass = 0x5343

const scheduleColumns = `id,workspace_id,name,definition_sealed,enabled,runs_as_user_id,runs_as_token_id,next_fire_at,suspended_reason,revision,created_at,updated_at,created_by,last_firing`

func (s *Store) CreateSchedule(ctx context.Context, schedule *resource.Schedule) error {
	if schedule == nil || schedule.ID.Validate() != nil || schedule.WorkspaceID <= 0 {
		return fmt.Errorf("%w: invalid schedule", resource.ErrInvalidResource)
	}
	sealed, err := s.sealSchedule(ctx, schedule)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schedule creation: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "schedule creation")
	// The count and the insert must not interleave with another creation.
	// SQLite has one connection, which serializes writers by itself.
	if s.dialect == sqldialect.PostgreSQL {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, scheduleLockClass, schedule.WorkspaceID); err != nil {
			return fmt.Errorf("lock schedules: %w", err)
		}
	}
	var count int
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM schedules WHERE workspace_id=?`), schedule.WorkspaceID).Scan(&count); err != nil {
		return fmt.Errorf("count schedules: %w", err)
	}
	if count >= resource.MaxSchedules {
		return fmt.Errorf("%w: a workspace holds at most %d schedules", domain.ErrInvalidInput, resource.MaxSchedules)
	}
	// #nosec G202 -- scheduleColumns is a constant.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO schedules(`+scheduleColumns+`) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`),
		string(schedule.ID), schedule.WorkspaceID, schedule.Name, sealed, s.dialect.Bool(schedule.Enabled), schedule.RunsAs.UserID,
		schedule.RunsAs.APITokenID, nullableTimeText(schedule.Status.NextFireAt), schedule.Status.SuspendedReason, schedule.Revision,
		sqldialect.Time(schedule.CreatedAt), sqldialect.Time(schedule.UpdatedAt), schedule.CreatedBy, ""); err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return resource.ErrAlreadyExists
		}
		return fmt.Errorf("insert schedule: %w", err)
	}
	if err := s.auditSchedule(ctx, tx, domain.AuditScheduleCreated, schedule); err != nil {
		return err
	}
	if err := s.appendScheduleEvent(ctx, tx, schedule); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) GetSchedule(ctx context.Context, workspaceID domain.WorkspaceID, ref string) (*resource.Schedule, error) {
	where, value := `workspace_id=? AND name=?`, ref
	if id, err := resource.ParseResourceID(ref); err == nil {
		where, value = `workspace_id=? AND id=?`, string(id)
	}
	schedules, err := s.querySchedules(ctx, where, workspaceID, value)
	if err != nil {
		return nil, err
	}
	if len(schedules) == 0 {
		return nil, resource.ErrScheduleNotFound
	}
	return &schedules[0], nil
}

func (s *Store) ListSchedules(ctx context.Context, workspaceID domain.WorkspaceID, after resource.ID, limit int) ([]resource.Schedule, error) {
	return s.querySchedules(ctx, `workspace_id=? AND id>? ORDER BY id LIMIT ?`, workspaceID, string(after), resource.PageLimit(limit))
}

// lastRunColumns name the latest run of a schedule that ended for itself,
// "ID state". The unique index on (workspace_id, schedule_id, scheduled_for)
// serves it.
const lastRunColumns = `COALESCE((SELECT o.id || ' ' || o.state FROM operations o
	WHERE o.workspace_id=schedules.workspace_id AND o.schedule_id=schedules.id AND o.schedule_id<>''
	AND o.state IN ('Succeeded','PartiallySucceeded','Failed','TimedOut','Interrupted')
	ORDER BY o.scheduled_for DESC LIMIT 1), '')`

func (s *Store) querySchedules(ctx context.Context, where string, args ...any) ([]resource.Schedule, error) {
	// #nosec G202 -- where is one of the constant clauses above; values are bound.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+scheduleColumns+`, `+lastRunColumns+` FROM schedules WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("query schedules: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query schedules") }()
	schedules := []resource.Schedule{}
	for rows.Next() {
		var item resource.Schedule
		var sealed, created, updated, last, lastRun string
		var next sql.NullString
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.Name, &sealed, &item.Enabled, &item.RunsAs.UserID, &item.RunsAs.APITokenID,
			&next, &item.Status.SuspendedReason, &item.Revision, &created, &updated, &item.CreatedBy, &last, &lastRun); err != nil {
			return nil, fmt.Errorf("read schedule: %w", err)
		}
		plain, err := s.cipher.Open(ctx, sealed, dataAAD(columnSchedule, item.WorkspaceID, string(item.ID), ""))
		if err != nil {
			return nil, fmt.Errorf("decrypt schedule: %w", err)
		}
		if err := json.Unmarshal(plain, &item.Spec); err != nil {
			return nil, fmt.Errorf("decode schedule: %w", err)
		}
		if last != "" {
			if err := decodeJSON(last, &item.Status.LastFiring); err != nil {
				return nil, err
			}
		}
		if id, state, ok := strings.Cut(lastRun, " "); ok {
			item.Status.LastRun = &resource.ScheduleRun{OperationID: resource.ID(id), State: resource.OperationState(state)}
		}
		if item.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
			return nil, err
		}
		if item.UpdatedAt, err = sqldialect.ParseTime(updated); err != nil {
			return nil, err
		}
		if next.Valid {
			at, err := sqldialect.ParseTime(next.String)
			if err != nil {
				return nil, err
			}
			item.Status.NextFireAt = &at
		}
		schedules = append(schedules, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate schedules: %w", err)
	}
	return schedules, nil
}

// UpdateSchedule replaces everything a write may change, if the schedule is
// still at revision expected.
func (s *Store) UpdateSchedule(ctx context.Context, schedule *resource.Schedule, expected uint64, change resource.ScheduleChange) error {
	if schedule == nil || schedule.Revision != expected+1 {
		return fmt.Errorf("%w: invalid schedule update", resource.ErrInvalidResource)
	}
	action, ok := map[resource.ScheduleChange]string{resource.ScheduleChanged: domain.AuditScheduleUpdated,
		resource.ScheduleRedefined: domain.AuditScheduleUpdated, resource.ScheduleEnabled: domain.AuditScheduleEnabled, resource.ScheduleDisabled: domain.AuditScheduleDisabled}[change]
	if !ok {
		return fmt.Errorf("%w: unknown schedule change", resource.ErrInvalidResource)
	}
	sealed, err := s.sealSchedule(ctx, schedule)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schedule update: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "schedule update")
	keepNext := 0
	if change == resource.ScheduleRedefined {
		keepNext = 1
	}
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE schedules SET definition_sealed=?,enabled=?,runs_as_user_id=?,runs_as_token_id=?,
		next_fire_at=CASE WHEN ?=1 THEN next_fire_at ELSE ? END,suspended_reason=?,revision=?,updated_at=?
		WHERE workspace_id=? AND id=? AND revision=?`),
		sealed, s.dialect.Bool(schedule.Enabled), schedule.RunsAs.UserID, schedule.RunsAs.APITokenID,
		keepNext, nullableTimeText(schedule.Status.NextFireAt), schedule.Status.SuspendedReason, schedule.Revision, sqldialect.Time(schedule.UpdatedAt),
		schedule.WorkspaceID, string(schedule.ID), expected)
	if err != nil {
		return fmt.Errorf("update schedule: %w", err)
	}
	if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
		return err
	}
	if err := s.auditSchedule(ctx, tx, action, schedule); err != nil {
		return err
	}
	if err := s.appendScheduleEvent(ctx, tx, schedule); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) DeleteSchedule(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, expected uint64) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin schedule deletion: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "schedule deletion")
	var name string
	err = tx.QueryRowContext(ctx, s.bind(`DELETE FROM schedules WHERE workspace_id=? AND id=? AND revision=? RETURNING name`),
		workspaceID, string(id), expected).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		var found int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT COUNT(*) FROM schedules WHERE workspace_id=? AND id=?`), workspaceID, string(id)).Scan(&found); err != nil {
			return fmt.Errorf("read schedule: %w", err)
		}
		if found == 0 {
			return resource.ErrScheduleNotFound
		}
		return resource.ErrConflict
	}
	if err != nil {
		return fmt.Errorf("delete schedule: %w", err)
	}
	if err := s.audit(ctx, tx, workspaceID, domain.AuditScheduleDeleted, domain.AuditTargetSchedule, string(id),
		map[string]string{"name": name, "revision": strconv.FormatUint(expected, 10)}); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) sealSchedule(ctx context.Context, schedule *resource.Schedule) (string, error) {
	encoded, err := json.Marshal(schedule.Spec)
	if err != nil {
		return "", fmt.Errorf("encode schedule: %w", err)
	}
	defer wipe(encoded)
	sealed, err := s.cipher.Seal(ctx, encoded, dataAAD(columnSchedule, schedule.WorkspaceID, string(schedule.ID), ""))
	if err != nil {
		return "", fmt.Errorf("encrypt schedule: %w", err)
	}
	return sealed, nil
}

// appendScheduleEvent wakes the Scheduler, so a written schedule is fired at
// its new time without waiting for a resync.
func (s *Store) appendScheduleEvent(ctx context.Context, tx *sql.Tx, schedule *resource.Schedule) error {
	event, err := eventing.NewScheduleEvent(schedule.WorkspaceID, schedule.ID, schedule.Revision, schedule.UpdatedAt)
	if err != nil {
		return fmt.Errorf("construct schedule event: %w", err)
	}
	return core.InsertHostEvent(ctx, tx, s.bind, event)
}

// auditSchedule records the name, revision, principal and a checksum of the
// definition. The task input is left out of the checksum: a
// hash of a short secret can be guessed.
func (s *Store) auditSchedule(ctx context.Context, tx *sql.Tx, action string, schedule *resource.Schedule) error {
	definition := schedule.Spec
	definition.Task = definition.Task.Redacted()
	document, err := json.Marshal(definition)
	if err != nil {
		return fmt.Errorf("encode schedule checksum: %w", err)
	}
	sum := sha256.Sum256(document)
	return s.audit(ctx, tx, schedule.WorkspaceID, action, domain.AuditTargetSchedule, string(schedule.ID), map[string]string{
		"name": schedule.Name, "revision": strconv.FormatUint(schedule.Revision, 10), "checksum": hex.EncodeToString(sum[:]),
		"runs_as_user_id": strconv.Itoa(schedule.RunsAs.UserID)})
}
