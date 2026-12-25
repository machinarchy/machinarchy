package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// approverRule keeps one person from approving their own change with a second
// account (ADR-122). Every place that records an approval asks it, after its
// check that the approver is not the requester. Rejecting never does.
type approverRule struct {
	memberGrants domain.MemberGrantStore
}

// checkApprover refuses with a *domain.OnePersonError when approver counts as
// one person with any of the requesters at now, naming the wait that ends last.
// When it cannot read who set up whom, the approval fails.
func (s *approverRule) checkApprover(ctx context.Context, workspaceID domain.WorkspaceID, approver int, now time.Time, requesters ...int) error {
	if s.memberGrants == nil {
		return errors.New("check the approver: this service cannot read who set up which account")
	}
	grants, err := s.memberGrants.ListMemberGrants(ctx, workspaceID, now.Add(-domain.OnePersonWait))
	if err != nil {
		return fmt.Errorf("check the approver: %w", err)
	}
	if len(grants) == 0 {
		return nil
	}
	first, err := s.memberGrants.FirstAccountCreatedAt(ctx)
	if err != nil {
		return fmt.Errorf("check the approver: %w", err)
	}
	var longest *domain.OnePersonError
	for _, requester := range requesters {
		err := domain.CheckOnePerson(requester, approver, grants, first, now)
		if err == nil {
			continue
		}
		var refusal *domain.OnePersonError
		if !errors.As(err, &refusal) {
			return err
		}
		if longest == nil || refusal.From.After(longest.From) {
			longest = refusal
		}
	}
	if longest != nil {
		return longest
	}
	return nil
}
