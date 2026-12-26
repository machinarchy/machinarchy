package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type memberService struct {
	users domain.UserStore
	fresh domain.FreshCodes
}

var _ domain.MemberService = (*memberService)(nil)

// NewMemberService creates the owner-only member administration service. fresh
// checks the code that making somebody an owner needs (ADR-123 §5); nil refuses it.
func NewMemberService(users domain.UserStore, fresh domain.FreshCodes) (domain.MemberService, error) {
	if users == nil {
		return nil, errors.New("member service requires a user store")
	}
	return &memberService{users: users, fresh: fresh}, nil
}

// authorizeMemberAdmin allows only human sessions whose role carries members:manage. The
// route layer enforces the same rule; repeating it here keeps the service safe
// if it is ever reused from another entry point.
func authorizeMemberAdmin(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 ||
		principal.APITokenID != 0 || !principal.Role.Allows(domain.PermissionMembersManage) {
		return domain.ErrPermissionDenied
	}
	return nil
}

func (s *memberService) List(ctx context.Context, principal domain.Principal) ([]domain.WorkspaceMember, error) {
	if ctx == nil {
		return nil, errors.New("member list context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	return s.users.ListWorkspaceMembers(ctx, principal.WorkspaceID)
}

func (s *memberService) SetRole(ctx context.Context, principal domain.Principal, userID int, role domain.Role) (*domain.WorkspaceMember, error) {
	if ctx == nil {
		return nil, errors.New("member role context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user ID must be positive", domain.ErrInvalidInput)
	}
	if !domain.ValidRole(role) {
		return nil, fmt.Errorf("%w: role must be owner, operator, or reader", domain.ErrInvalidInput)
	}

	members, err := s.users.ListWorkspaceMembers(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, err
	}
	var target *domain.WorkspaceMember
	for i := range members {
		if members[i].UserID == userID {
			target = &members[i]
			break
		}
	}
	if target == nil {
		return nil, domain.ErrUserNotFound
	}
	if target.Role == role {
		return target, nil // already in the requested state; nothing to change or record
	}

	// Otherwise a stolen session makes itself a second owner.
	if role == domain.RoleOwner {
		if s.fresh == nil {
			return nil, domain.ErrFreshCodeRequired
		}
		if err := s.fresh.SpendFreshCode(ctx, principal, domain.SecondFactorForOwner); err != nil {
			return nil, err
		}
	}

	previous := target.Role
	// The store enforces "keep at least one owner" atomically with the update.
	if err := s.users.UpdateWorkspaceMemberRole(ctx, principal.WorkspaceID, userID, role, principal.UserID); err != nil {
		return nil, err
	}
	target.Role = role
	slog.Info("audit",
		"event", "member.role_changed",
		"actor_user_id", principal.UserID,
		"workspace_id", principal.WorkspaceID,
		"target_user_id", userID,
		"previous_role", string(previous),
		"new_role", string(role),
	)
	return target, nil
}

func (s *memberService) Remove(ctx context.Context, principal domain.Principal, userID int) error {
	if ctx == nil {
		return errors.New("member remove context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return err
	}
	if userID <= 0 {
		return fmt.Errorf("%w: user ID must be positive", domain.ErrInvalidInput)
	}
	// The store keeps at least one owner atomically with the delete, which also
	// covers an owner removing themselves.
	if err := s.users.RemoveWorkspaceMember(ctx, principal.WorkspaceID, userID); err != nil {
		return err
	}
	slog.Info("audit",
		"event", "member.removed",
		"actor_user_id", principal.UserID,
		"workspace_id", principal.WorkspaceID,
		"target_user_id", userID,
	)
	return nil
}

func (s *memberService) SetEnvironmentRole(ctx context.Context, principal domain.Principal, userID, environmentID int, role domain.Role) (*domain.WorkspaceMember, error) {
	if ctx == nil {
		return nil, errors.New("member environment role context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	if userID <= 0 || environmentID <= 0 {
		return nil, fmt.Errorf("%w: user and environment IDs must be positive", domain.ErrInvalidInput)
	}
	if !domain.ValidEnvironmentRole(role) {
		return nil, domain.ErrEnvironmentRoleInvalid
	}
	member, err := s.member(ctx, principal.WorkspaceID, userID)
	if err != nil {
		return nil, err
	}
	if member.Role == domain.RoleOwner {
		return nil, domain.ErrEnvironmentRoleInvalid // owners hold every role everywhere
	}
	if err := s.users.SetMemberEnvironmentRole(ctx, principal.WorkspaceID, userID, environmentID, role); err != nil {
		return nil, err
	}
	return s.member(ctx, principal.WorkspaceID, userID)
}

func (s *memberService) ClearEnvironmentRole(ctx context.Context, principal domain.Principal, userID, environmentID int) (*domain.WorkspaceMember, error) {
	if ctx == nil {
		return nil, errors.New("member environment role context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	if userID <= 0 || environmentID <= 0 {
		return nil, fmt.Errorf("%w: user and environment IDs must be positive", domain.ErrInvalidInput)
	}
	if err := s.users.ClearMemberEnvironmentRole(ctx, principal.WorkspaceID, userID, environmentID); err != nil {
		return nil, err
	}
	return s.member(ctx, principal.WorkspaceID, userID)
}

// member returns one member of the workspace, or ErrUserNotFound.
func (s *memberService) member(ctx context.Context, workspaceID domain.WorkspaceID, userID int) (*domain.WorkspaceMember, error) {
	members, err := s.users.ListWorkspaceMembers(ctx, workspaceID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].UserID == userID {
			return &members[i], nil
		}
	}
	return nil, domain.ErrUserNotFound
}
