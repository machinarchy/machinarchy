package operations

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

// CancelWaitingOf cancels every run of a user that waits for approval, whoever
// or whatever made it in their name. It is part of removing a member, in the
// same transaction (ADR-139 §6). Nothing of these runs has started.
func (s *Store) CancelWaitingOf(ctx context.Context, workspaceID domain.WorkspaceID, userID int, now time.Time) error {
	return s.inTx(ctx, "cancel waiting Operations", func(ctx context.Context, tx *sql.Tx) error {
		at := sqldialect.Time(now)
		// The condition is checked again after the wait for a row, so a run that an
		// owner approves at this moment is either theirs or cancelled, never both.
		rows, err := tx.QueryContext(ctx, s.bind(`UPDATE operations SET state = ?, revision = revision + 1, cancel_asked = ?, finished_at = ?
			WHERE workspace_id = ? AND actor_user_id = ? AND state = ? RETURNING id, revision`), string(resource.OperationCancelled), s.dialect.Bool(true), at,
			workspaceID, userID, string(resource.OperationPendingApproval))
		if err != nil {
			return fmt.Errorf("cancel waiting Operations: %w", err)
		}
		cancelled, err := scanCancelled(rows, workspaceID, now)
		sqldialect.CloseRows(rows, s.logger, "cancel waiting Operations")
		if err != nil {
			return err
		}
		for _, operation := range cancelled {
			if err := s.finishUnstarted(ctx, tx, operation); err != nil {
				return err
			}
			if err := s.audit(ctx, tx, workspaceID, domain.AuditOperationUpdated, domain.AuditTargetOperation, string(operation.ID),
				map[string]string{"state": string(resource.OperationCancelled), "reason": domain.AuditReasonMemberRemoved}); err != nil {
				return err
			}
		}
		return nil
	})
}

func scanCancelled(rows *sql.Rows, workspaceID domain.WorkspaceID, now time.Time) ([]*resource.Operation, error) {
	var cancelled []*resource.Operation
	for rows.Next() {
		finished := now.UTC()
		operation := &resource.Operation{WorkspaceID: workspaceID, FinishedAt: &finished}
		operation.Status.State = resource.OperationCancelled
		if err := rows.Scan(&operation.ID, &operation.Revision); err != nil {
			return nil, fmt.Errorf("read a cancelled Operation: %w", err)
		}
		cancelled = append(cancelled, operation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read cancelled Operations: %w", err)
	}
	slices.SortFunc(cancelled, func(a, b *resource.Operation) int { return cmp.Compare(a.ID, b.ID) })
	return cancelled, nil
}
