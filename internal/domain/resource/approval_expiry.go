package resource

import (
	"context"
	"errors"
	"time"
)

// ExpireApprovals cancels pending runs whose approval window closed before
// now and reports how many it cancelled (ADR-066). A run someone decided or
// cancelled meanwhile is skipped.
func ExpireApprovals(ctx context.Context, operations OperationRepository, now time.Time, limit int) (int, error) {
	approvals, ok := operations.(OperationApprovalRepository)
	if !ok {
		return 0, nil
	}
	keys, err := approvals.ListExpiredApprovals(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	expired := 0
	for _, key := range keys {
		cancelled, err := ExpireApprovalOf(ctx, operations, approvals, key, now)
		if err != nil {
			return expired, err
		}
		if cancelled {
			expired++
		}
	}
	return expired, nil
}

// ExpireApprovalOf cancels one pending run if its window closed before now,
// and reports whether it did. The Operation controller uses it.
func ExpireApprovalOf(ctx context.Context, operations OperationRepository, approvals OperationApprovalRepository,
	key OperationKey, now time.Time) (bool, error) {
	op, err := operations.GetOperation(ctx, key.WorkspaceID, key.ID)
	if err != nil {
		return false, err
	}
	expected := op.Revision
	if op.Status.Approval == nil || now.Before(op.Status.Approval.ExpiresAt) || op.ExpireApproval(now) != nil {
		return false, nil //nolint:nilerr // an approval that cannot expire is left alone
	}
	if err := approvals.DecideOperationApproval(ctx, op, expected, nil); err != nil {
		if errors.Is(err, ErrConflict) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
