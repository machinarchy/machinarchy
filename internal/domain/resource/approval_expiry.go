package resource

import (
	"context"
	"errors"
	"time"
)

// ExpireApprovals cancels pending runs whose approval window closed before
// now and reports how many it cancelled (ADR-066). A run someone decided or
// cancelled meanwhile is skipped. The Operation worker calls it periodically.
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
		op, err := operations.GetOperation(ctx, key.WorkspaceID, key.ID)
		if err != nil {
			return expired, err
		}
		expected := op.Revision
		if err = op.ExpireApproval(now); err != nil {
			continue
		}
		if err = approvals.DecideOperationApproval(ctx, op, expected); err != nil {
			if errors.Is(err, ErrConflict) {
				continue
			}
			return expired, err
		}
		expired++
	}
	return expired, nil
}
