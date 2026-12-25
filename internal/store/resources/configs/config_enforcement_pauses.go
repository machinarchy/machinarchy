package configs

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

const pauseColumns = `id,kind,host_id,starts_at,ends_at,reason,created_by,created_by_token,created_at`

func (s *Store) queryPauses(ctx context.Context, q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, workspaceID domain.WorkspaceID, assignmentID resource.ID) ([]resource.ConfigEnforcementPause, error) {
	rows, err := q.QueryContext(ctx, s.bind(`SELECT `+pauseColumns+` FROM config_enforcement_pauses WHERE workspace_id=? AND assignment_id=?`),
		workspaceID, string(assignmentID))
	if err != nil {
		return nil, fmt.Errorf("list config enforcement pauses: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var pauses []resource.ConfigEnforcementPause
	for rows.Next() {
		pause := resource.ConfigEnforcementPause{WorkspaceID: workspaceID, AssignmentID: assignmentID}
		var starts, ends, created string
		if err := rows.Scan(&pause.ID, &pause.Kind, &pause.HostID, &starts, &ends, &pause.Reason, &pause.CreatedBy, &pause.CreatedByTokenID, &created); err != nil {
			return nil, fmt.Errorf("scan config enforcement pause: %w", err)
		}
		for target, text := range map[*time.Time]string{&pause.StartsAt: starts, &pause.EndsAt: ends, &pause.CreatedAt: created} {
			if *target, err = sqldialect.ParseTime(text); err != nil {
				return nil, err
			}
		}
		pauses = append(pauses, pause)
	}
	return pauses, rows.Err()
}

// ListConfigEnforcementPauses implements resource.ConfigEnforcementPauseRepository.
func (s *Store) ListConfigEnforcementPauses(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID resource.ID, endsAfter time.Time) ([]resource.ConfigEnforcementPause, error) {
	pauses, err := s.queryPauses(ctx, s.db, workspaceID, assignmentID)
	if err != nil {
		return nil, err
	}
	pauses = slices.DeleteFunc(pauses, func(p resource.ConfigEnforcementPause) bool { return !p.EndsAt.After(endsAfter) })
	slices.SortFunc(pauses, func(a, b resource.ConfigEnforcementPause) int {
		if c := a.EndsAt.Compare(b.EndsAt); c != 0 {
			return c
		}
		return strings.Compare(string(a.ID), string(b.ID))
	})
	return pauses, nil
}

// lockAssignment locks an assignment and then reads it, so that what is checked
// about it and what hangs on it still holds when the transaction writes. The
// list is empty when there is no such assignment.
func (s *Store) lockAssignment(ctx context.Context, tx *sql.Tx, strength string, workspaceID domain.WorkspaceID, id resource.ID) ([]resource.ConfigAssignment, error) {
	if err := s.core.LockRows(ctx, tx, "config_assignments", strength, workspaceID, id); err != nil {
		return nil, err
	}
	return s.queryAssignments(ctx, tx, `workspace_id=? AND id=?`, workspaceID, string(id))
}

// CreateConfigEnforcementPause implements resource.ConfigEnforcementPauseRepository.
func (s *Store) CreateConfigEnforcementPause(ctx context.Context, pause *resource.ConfigEnforcementPause) error {
	if err := pause.Validate(); err != nil {
		return err
	}
	return s.inTx(ctx, "config enforcement pause create", func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.lockAssignment(ctx, tx, "NO KEY UPDATE", pause.WorkspaceID, pause.AssignmentID)
		if err != nil {
			return err
		}
		if len(current) == 0 {
			return resource.ErrConfigAssignmentNotFound
		}
		held, err := s.queryPauses(ctx, tx, pause.WorkspaceID, pause.AssignmentID)
		if err != nil {
			return err
		}
		live := 0
		for _, old := range held {
			if old.EndsAt.After(pause.CreatedAt) {
				live++
				continue
			}
			if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_enforcement_pauses WHERE workspace_id=? AND id=?`), pause.WorkspaceID, string(old.ID)); err != nil {
				return fmt.Errorf("drop ended config enforcement pause: %w", err)
			}
		}
		if live >= resource.MaxPausesPerAssignment {
			return fmt.Errorf("%w: an assignment holds at most %d windows and suppressions that have not ended", resource.ErrInvalidResource, resource.MaxPausesPerAssignment)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_enforcement_pauses(id,assignment_id,workspace_id,kind,host_id,starts_at,ends_at,reason,created_by,created_by_token,created_at)
			VALUES(?,?,?,?,?,?,?,?,?,?,?)`), string(pause.ID), string(pause.AssignmentID), pause.WorkspaceID, pause.Kind, string(pause.HostID),
			sqldialect.Time(pause.StartsAt), sqldialect.Time(pause.EndsAt), pause.Reason, pause.CreatedBy, pause.CreatedByTokenID, sqldialect.Time(pause.CreatedAt)); err != nil {
			return fmt.Errorf("create config enforcement pause: %w", err)
		}
		return s.audit(ctx, tx, pause.WorkspaceID, domain.AuditConfigAssignmentEnforcementPaused, domain.AuditTargetAssignment, string(pause.AssignmentID),
			pauseDetails(current[0].Name, pause))
	})
}

// DeleteConfigEnforcementPause implements resource.ConfigEnforcementPauseRepository.
func (s *Store) DeleteConfigEnforcementPause(ctx context.Context, workspaceID domain.WorkspaceID, assignmentID, id resource.ID) error {
	return s.inTx(ctx, "config enforcement pause delete", func(ctx context.Context, tx *sql.Tx) error {
		current, err := s.lockAssignment(ctx, tx, "NO KEY UPDATE", workspaceID, assignmentID)
		if err != nil {
			return err
		}
		if len(current) == 0 {
			return resource.ErrConfigAssignmentNotFound
		}
		held, err := s.queryPauses(ctx, tx, workspaceID, assignmentID)
		if err != nil {
			return err
		}
		index := slices.IndexFunc(held, func(p resource.ConfigEnforcementPause) bool { return p.ID == id })
		if index < 0 {
			return resource.ErrConfigEnforcementPauseNotFound
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM config_enforcement_pauses WHERE workspace_id=? AND assignment_id=? AND id=?`),
			workspaceID, string(assignmentID), string(id)); err != nil {
			return fmt.Errorf("delete config enforcement pause: %w", err)
		}
		return s.audit(ctx, tx, workspaceID, domain.AuditConfigAssignmentEnforcementResumed, domain.AuditTargetAssignment, string(assignmentID),
			pauseDetails(current[0].Name, &held[index]))
	})
}

func pauseDetails(name string, pause *resource.ConfigEnforcementPause) map[string]string {
	details := map[string]string{"name": name, "pause_id": string(pause.ID), "kind": pause.Kind, "reason": pause.Reason,
		"starts_at": sqldialect.Time(pause.StartsAt), "ends_at": sqldialect.Time(pause.EndsAt)}
	if pause.HostID != "" {
		details["host_id"] = string(pause.HostID)
	}
	if pause.CreatedBy > 0 {
		details["created_by"] = strconv.Itoa(pause.CreatedBy)
	}
	return details
}
