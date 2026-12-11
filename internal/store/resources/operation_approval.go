package resources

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

var _ resource.OperationApprovalRepository = (*Store)(nil)

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// readApproval returns the approval record of an Operation, nil when it needed none.
func (s *Store) readApproval(ctx context.Context, q queryer, id resource.ID) (*resource.OperationApproval, error) {
	var expires, decision string
	var decidedBy int
	var decidedAt sql.NullString
	err := q.QueryRowContext(ctx, s.bind(`SELECT expires_at, decision, decided_by_user_id, decided_at FROM operation_approvals WHERE operation_id = ?`),
		string(id)).Scan(&expires, &decision, &decidedBy, &decidedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read Operation approval: %w", err)
	}
	approval := &resource.OperationApproval{Decision: decision, DecidedByUserID: decidedBy}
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
	case resource.ApprovalRejected:
		action = domain.AuditOperationRejected
	case resource.ApprovalExpired:
		action = domain.AuditOperationApprovalExpired
	default:
		return fmt.Errorf("%w: unknown approval decision", resource.ErrInvalidResource)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Operation approval: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "Operation approval")
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE operations SET state = ?, revision = ?, finished_at = ?
		WHERE workspace_id = ? AND id = ? AND revision = ? AND state = ?`), string(op.Status.State), op.Revision, nullableTimeText(op.FinishedAt),
		op.WorkspaceID, string(op.ID), expectedRevision, string(resource.OperationPendingApproval))
	if err != nil {
		return fmt.Errorf("update Operation for approval: %w", err)
	}
	if err := sqldialect.RowsAffected(result, resource.ErrConflict); err != nil {
		return err
	}
	if op.IsTerminal() {
		if _, err = tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ? WHERE operation_id = ? AND state = ?`),
			string(resource.TargetCancelled), string(op.ID), string(resource.TargetPending)); err != nil {
			return fmt.Errorf("cancel targets of an undecided Operation: %w", err)
		}
	}
	if _, err = tx.ExecContext(ctx, s.bind(`UPDATE operation_approvals SET decision = ?, decided_by_user_id = ?, decided_at = ? WHERE operation_id = ?`),
		approval.Decision, approval.DecidedByUserID, sqldialect.Time(*approval.DecidedAt), string(op.ID)); err != nil {
		return fmt.Errorf("record Operation approval: %w", err)
	}
	if op.IsTerminal() {
		var ownerKind, ownerID string
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT owner_kind, owner_id FROM operations WHERE id = ?`), string(op.ID)).Scan(&ownerKind, &ownerID); err != nil {
			return fmt.Errorf("read Operation owner: %w", err)
		}
		if err := s.appendOperationFinished(ctx, tx, op, ownerKind, resource.ID(ownerID)); err != nil {
			return err
		}
	}
	if err := s.insertConfigPolicyDecision(ctx, tx, decision); err != nil {
		return err
	}
	if err := s.audit(ctx, tx, op.WorkspaceID, action, domain.AuditTargetOperation, string(op.ID),
		map[string]string{"targets": fmt.Sprint(len(op.Status.Targets))}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Operation approval: %w", err)
	}
	return nil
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
