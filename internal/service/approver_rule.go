package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// approverRule keeps one person from approving their own change with a second
// account (ADR-122). Every place that records an approval asks it, after its
// check that the approver is not the requester. Rejecting never does.
type approverRule struct {
	memberGrants domain.MemberGrantStore
	// fresh checks the code of the only owner; nil: they cannot confirm.
	fresh domain.FreshCodes
	// notices mails the only owner what they confirmed; nil: nobody is told.
	notices domain.ConfirmationNotices
}

// mayRelease says how principal may let a change of the requesters go on. An
// empty note is an approval by another owner. Otherwise principal is the only
// owner, who can confirm it instead (ADR-123 §6): the note says why, and
// spendConfirmation must follow once nothing else can refuse. The store counts the
// owners again where it writes the confirmation, so one who comes or goes in
// between ends in ErrConflict. self is the error
// for somebody who decides about their own change.
func (s *approverRule) mayRelease(ctx context.Context, principal domain.Principal, now time.Time, self error, requesters ...int) (note string, err error) {
	refusal := self
	if !slices.Contains(requesters, principal.UserID) {
		refusal = s.checkApprover(ctx, principal.WorkspaceID, principal.UserID, now, requesters...)
		if refusal == nil || !errors.Is(refusal, domain.ErrOnePerson) {
			return "", refusal
		}
	}
	if s.fresh == nil || s.memberGrants == nil || principal.APITokenID != 0 || principal.Role != domain.RoleOwner {
		return "", refusal
	}
	owners, lost, err := s.memberGrants.CountOwners(ctx, principal.WorkspaceID)
	if err != nil {
		return "", fmt.Errorf("check the approver: %w", err)
	}
	if owners != 1 {
		return "", refusal
	}
	if from := lost.Add(domain.OnlyOwnerWait); !lost.IsZero() && now.Before(from) {
		return "", &domain.OnlyOwnerWaitError{From: from}
	}
	return domain.OnlyOwnerNote(refusal), nil
}

// whoCanApprove says who could let a run of principal go on at the time at:
// another owner, only principal with a fresh code, or nobody. It asks the same
// rules as mayRelease, for everybody who might decide.
func (s *approverRule) whoCanApprove(ctx context.Context, principal domain.Principal, at time.Time) (string, error) {
	if s.memberGrants == nil {
		return "", errors.New("check the approver: this service cannot read who is an owner")
	}
	owners, err := s.memberGrants.ListOwners(ctx, principal.WorkspaceID)
	if err != nil {
		return "", fmt.Errorf("check the approver: %w", err)
	}
	for _, owner := range owners {
		if owner == principal.UserID {
			continue
		}
		err := s.checkApprover(ctx, principal.WorkspaceID, owner, at, principal.UserID)
		if err == nil {
			return resource.ApproverOther, nil
		}
		if !errors.Is(err, domain.ErrOnePerson) {
			return "", err
		}
	}
	if len(owners) != 1 || s.fresh == nil {
		return resource.ApproverNobody, nil
	}
	_, lost, err := s.memberGrants.CountOwners(ctx, principal.WorkspaceID)
	if err != nil {
		return "", fmt.Errorf("check the approver: %w", err)
	}
	if !lost.IsZero() && at.Before(lost.Add(domain.OnlyOwnerWait)) {
		return resource.ApproverNobody, nil
	}
	if owners[0] == principal.UserID {
		return resource.ApproverSelf, nil
	}
	return resource.ApproverOther, nil
}

// spendConfirmation uses up the fresh code of a confirmation; an approval needs
// none. A change that is written again after a conflict passes the same spent, so
// that one request uses one code.
func (s *approverRule) spendConfirmation(ctx context.Context, principal domain.Principal, note string, spent *bool) error {
	if note == "" || *spent {
		return nil
	}
	if err := s.fresh.SpendFreshCode(ctx, principal, domain.SecondFactorForConfirm); err != nil {
		return err
	}
	*spent = true
	return nil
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
