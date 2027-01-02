package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readApproval returns the approval record of an Operation, nil when it needed none.
func (s *Store) readApproval(ctx context.Context, q queryer, id resource.ID) (*resource.OperationApproval, error) {
	var expires, decision, note string
	var decidedBy int
	var decidedAt sql.NullString
	err := q.QueryRowContext(ctx, s.bind(`SELECT expires_at, decision, decided_by_user_id, decided_at, note FROM operation_approvals WHERE operation_id = ?`),
		string(id)).Scan(&expires, &decision, &decidedBy, &decidedAt, &note)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Operation approval: %w", err)
	}
	approval := &resource.OperationApproval{Decision: decision, DecidedByUserID: decidedBy, Note: note}
	if approval.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if approval.DecidedAt, err = sqldialect.ParseNullTime(decidedAt); err != nil {
		return nil, err
	}
	return approval, nil
}

// DecideOperationApproval implements resource.OperationApprovalRepository.
// op was moved by Approve, Reject or ExpireApproval from the stored revision
// expectedRevision; the swap fails with ErrConflict when someone else decided
// or cancelled first, so a run is decided once.
func (s *Store) DecideOperationApproval(ctx context.Context, op *resource.Operation, expectedRevision uint64,
	decision *resource.ConfigPolicyDecision) error {
	if op == nil || op.Status.Approval == nil || op.Status.Approval.Decision == "" || op.Status.Approval.DecidedAt == nil || op.Revision != expectedRevision+1 {
		return fmt.Errorf("%w: a decided Operation with its approval record is required", resource.ErrInvalidResource)
	}
	if err := op.Validate(); err != nil {
		return err
	}
	approval := op.Status.Approval
	var action string
	switch approval.Decision {
	case resource.ApprovalApproved:
		action = domain.AuditOperationApproved
	case resource.ApprovalConfirmed:
		action = domain.AuditOperationConfirmed
	case resource.ApprovalRejected:
		action = domain.AuditOperationRejected
	case resource.ApprovalExpired:
		action = domain.AuditOperationApprovalExpired
	default:
		return fmt.Errorf("%w: unknown approval decision", resource.ErrInvalidResource)
	}
	// Preparing a host gives root on it: the store itself refuses who may not let
	// that go. That the confirming owner is the only one is counted below.
	if op.Spec.Task.Name == resource.TaskExecutorPrepare && approval.Released() && !op.MayPrepareHosts() {
		return fmt.Errorf("%w: a preparation needs a second owner, or the only owner for at most %d hosts", resource.ErrConflict, resource.MaxPrepareHostsAlone)
	}
	return s.inTx(ctx, "Operation approval", func(ctx context.Context, tx *sql.Tx) error {
		// Before any write: whoever removes a member locks the members first, too.
		if approval.Decision == resource.ApprovalConfirmed {
			if err := s.core.KeepOnlyOwner(ctx, tx, op.WorkspaceID, approval.DecidedByUserID, *approval.DecidedAt); err != nil {
				return err
			}
		}
		result, err := tx.ExecContext(ctx, s.bind(`UPDATE operations SET state = ?, revision = ?, finished_at = ?
		WHERE workspace_id = ? AND id = ? AND revision = ? AND state = ?`), string(op.Status.State), op.Revision, nullableTimeText(op.FinishedAt),
			op.WorkspaceID, string(op.ID), expectedRevision, string(resource.OperationPendingApproval))
		if err != nil {
			return fmt.Errorf("update Operation for approval: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_approvals SET decision = ?, decided_by_user_id = ?, decided_at = ?, note = ? WHERE operation_id = ?`),
			approval.Decision, approval.DecidedByUserID, sqldialect.Time(*approval.DecidedAt), approval.Note, string(op.ID)); err != nil {
			return fmt.Errorf("record Operation approval: %w", err)
		}
		if op.IsTerminal() {
			if err := s.finishUnstarted(ctx, tx, op); err != nil {
				return err
			}
		}
		if err := s.insertConfigPolicyDecision(ctx, tx, decision); err != nil {
			return err
		}
		details := map[string]string{"targets": fmt.Sprint(len(op.Status.Targets))}
		if approval.Note != "" {
			details["note"] = approval.Note
		}
		if len(op.RoleMissingIn) > 0 {
			details["role_missing_in"] = environmentList(op.RoleMissingIn)
		}
		if err := s.audit(ctx, tx, op.WorkspaceID, action, domain.AuditTargetOperation, string(op.ID), details); err != nil {
			return err
		}
		return nil
	})
}

// finishUnstarted cancels the targets of an Operation that ended without running
// and tells that it finished.
func (s *Store) finishUnstarted(ctx context.Context, tx *sql.Tx, op *resource.Operation) error {
	if _, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ? WHERE operation_id = ? AND state = ?`),
		string(resource.TargetCancelled), string(op.ID), string(resource.TargetPending)); err != nil {
		return fmt.Errorf("cancel targets of an undecided Operation: %w", err)
	}
	var ownerKind, ownerID string
	if err := tx.QueryRowContext(ctx, s.bind(`SELECT owner_kind, owner_id FROM operations WHERE id = ?`), string(op.ID)).Scan(&ownerKind, &ownerID); err != nil {
		return fmt.Errorf("read Operation owner: %w", err)
	}
	return s.appendOperationFinished(ctx, tx, op, ownerKind, resource.ID(ownerID))
}

// ListExpiredApprovals implements resource.OperationApprovalRepository.
func (s *Store) ListExpiredApprovals(ctx context.Context, now time.Time, limit int) ([]resource.OperationKey, error) {
	if limit < 1 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT o.workspace_id, o.id FROM operations o JOIN operation_approvals a ON a.operation_id = o.id
		WHERE o.state = ? AND a.decision = '' AND a.expires_at < ? ORDER BY a.expires_at, o.id LIMIT ?`),
		string(resource.OperationPendingApproval), sqldialect.Time(now), limit)
	if err != nil {
		return nil, fmt.Errorf("list expired approvals: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "query expired approvals") }()
	var keys []resource.OperationKey
	for rows.Next() {
		var key resource.OperationKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("scan expired approval: %w", err)
		}
		keys = append(keys, key)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate expired approvals: %w", err)
	}
	return keys, nil
}
