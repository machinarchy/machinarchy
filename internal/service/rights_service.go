package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// RightsService says who may do what (ADR-131 §4). It only reads.
type RightsService struct {
	users        domain.UserStore
	access       domain.AccessStore
	environments domain.EnvironmentStore
	now          func() time.Time
}

// NewRightsService creates the service.
func NewRightsService(users domain.UserStore, access domain.AccessStore, environments domain.EnvironmentStore) (*RightsService, error) {
	if users == nil || access == nil || environments == nil {
		return nil, errors.New("rights service requires the user, access and environment stores")
	}
	return &RightsService{users: users, access: access, environments: environments, now: time.Now}, nil
}

// List returns one page of members, then of each member's API tokens, and the
// cursor of the next page, "" on the last. A signed-in owner sees everybody;
// everybody else sees their own line.
func (s *RightsService) List(ctx context.Context, principal domain.Principal, query domain.RightsQuery) ([]domain.RightsSubject, string, error) {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !domain.ValidRole(principal.Role) {
		return nil, "", domain.ErrPermissionDenied
	}
	offset := 0
	if query.Cursor != "" {
		n, err := strconv.Atoi(query.Cursor)
		if err != nil || n <= 0 {
			return nil, "", fmt.Errorf("%w: the cursor is not one that this list gave", domain.ErrInvalidInput)
		}
		offset = n
	}
	environments, err := s.environments.ListEnvironments(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	if query.Environment != "" {
		at := slices.IndexFunc(environments, func(e *domain.Environment) bool { return e.Name == query.Environment })
		if at < 0 {
			return nil, "", fmt.Errorf("%w: no environment is named %q", domain.ErrInvalidInput, query.Environment)
		}
		environments = environments[at : at+1]
	}
	members, err := s.users.ListWorkspaceMembers(ctx, principal.WorkspaceID)
	if err != nil {
		return nil, "", err
	}
	all := principal.Role == domain.RoleOwner && principal.APITokenID == 0
	subjects, err := s.subjects(ctx, principal, members, environments, all)
	if err != nil {
		return nil, "", err
	}
	if query.Who != "" {
		subjects = slices.DeleteFunc(subjects, func(r domain.RightsSubject) bool { return r.Name != query.Who })
		if !all && len(subjects) == 0 {
			return nil, "", domain.ErrRightsOfOthers
		}
	}
	if query.Environment != "" {
		// A token limited to other environments has no line here.
		subjects = slices.DeleteFunc(subjects, func(r domain.RightsSubject) bool { return len(r.Environments) == 0 })
	}
	limit := query.Limit
	if limit <= 0 {
		limit = domain.DefaultRightsPage
	}
	limit = min(limit, domain.MaxRightsPage)
	from := min(offset, len(subjects))
	to := min(from+limit, len(subjects))
	next := ""
	if to < len(subjects) {
		next = strconv.Itoa(to)
	}
	return subjects[from:to], next, nil
}

// subjects builds every line the caller may see: all of them, or their own.
func (s *RightsService) subjects(ctx context.Context, principal domain.Principal, members []domain.WorkspaceMember, environments []*domain.Environment, all bool) ([]domain.RightsSubject, error) {
	var people, tokens []domain.RightsSubject
	for _, member := range members {
		if !all && member.UserID != principal.UserID {
			continue
		}
		roles := map[int]domain.Role{}
		for _, r := range member.EnvironmentRoles {
			roles[r.EnvironmentID] = r.Role
		}
		if all || principal.APITokenID == 0 {
			people = append(people, memberRights(member, roles, environments))
		}
		if !all && principal.APITokenID == 0 {
			continue
		}
		own, err := s.tokensOf(ctx, principal, member.UserID)
		if err != nil {
			return nil, err
		}
		for _, token := range own {
			if all || token.ID == principal.APITokenID {
				tokens = append(tokens, tokenRights(token, member, roles, environments))
			}
		}
	}
	return append(people, tokens...), nil
}

// tokensOf returns a member's tokens that still work.
func (s *RightsService) tokensOf(ctx context.Context, principal domain.Principal, userID int) ([]domain.APIToken, error) {
	var live []domain.APIToken
	for cursor := ""; ; {
		page, next, err := s.access.ListAPITokens(ctx, userID, principal.WorkspaceID, cursor, domain.MaxTokenPage)
		if err != nil {
			return nil, err
		}
		for _, token := range page {
			if token.RevokedAt == nil && (token.ExpiresAt == nil || token.ExpiresAt.After(s.now())) {
				live = append(live, token)
			}
		}
		if next == "" {
			return live, nil
		}
		cursor = next
	}
}

func memberRights(member domain.WorkspaceMember, roles map[int]domain.Role, environments []*domain.Environment) domain.RightsSubject {
	subject := domain.RightsSubject{Kind: "member", ID: member.UserID, Name: member.Username, Role: member.Role,
		Environments: []domain.RightsInEnvironment{}}
	for _, e := range environments {
		in := domain.RightsInEnvironment{EnvironmentID: e.ID, Environment: e.Name,
			Role: domain.RoleInEnvironment(member.Role, roles, e.ID), From: domain.RightsFromWorkspace}
		if in.Role != member.Role {
			in.From = domain.RightsFromEnvironment
		}
		subject.Environments = append(subject.Environments, in)
	}
	return subject
}

// tokenRights says what a token may do now: never more than its own role, nor
// than what its creator holds. A token does not take the creator's roles in
// single environments unless it was limited to them (ADR-111 §5).
func tokenRights(token domain.APIToken, creator domain.WorkspaceMember, roles map[int]domain.Role, environments []*domain.Environment) domain.RightsSubject {
	subject := domain.RightsSubject{Kind: "token", ID: token.ID, Name: token.Name, User: creator.Username,
		Role: domain.EffectiveRole(token.Role, creator.Role), Only: token.Only, Limited: token.EnvironmentScoped,
		Environments: []domain.RightsInEnvironment{}}
	var scope map[int]domain.Role
	if token.EnvironmentScoped {
		subject.Role = token.Role
		scope = domain.TokenScope(token.Environments, token.Role, creator.Role, roles)
	}
	for _, e := range environments {
		in := domain.RightsInEnvironment{EnvironmentID: e.ID, Environment: e.Name, Role: subject.Role, From: domain.RightsFromWorkspace}
		if scope != nil {
			role, listed := scope[e.ID]
			if !listed || role == "" {
				continue
			}
			in.Role, in.From = role, domain.RightsFromToken
		}
		subject.Environments = append(subject.Environments, in)
	}
	return subject
}
