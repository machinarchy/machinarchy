package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Host Groups (ADR-071 §5): reading needs inventory:read, writing
// inventory:write.

var errNoHostGroups = fmt.Errorf("%w: this server stores no host groups", domain.ErrInvalidInput)

// checkGroupSelector refuses a selector this server could not evaluate.
func (s *ManagedResourceService) checkGroupSelector(spec resource.HostGroupSpec) error {
	if s.groups == nil {
		return errNoHostGroups
	}
	if strings.TrimSpace(spec.Selector) == "" {
		return nil
	}
	selector, err := domain.ParseSelector(spec.Selector)
	if err != nil {
		return err
	}
	return s.checkHostSelector(selector)
}

func (s *ManagedResourceService) CreateHostGroup(ctx context.Context, principal domain.Principal, name string, spec resource.HostGroupSpec) (*resource.HostGroup, error) {
	if err := authorizeManagedHost(principal); err != nil {
		return nil, err
	}
	if err := s.checkGroupSelector(spec); err != nil {
		return nil, err
	}
	group, err := resource.NewHostGroup(principal.WorkspaceID, name, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.groups.CreateHostGroup(ctx, group, spec.Includes); err != nil {
		return nil, err
	}
	return group, nil
}

// GetHostGroup finds a group by ID or name.
func (s *ManagedResourceService) GetHostGroup(ctx context.Context, principal domain.Principal, ref string) (*resource.HostGroup, error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	if s.groups == nil {
		return nil, errNoHostGroups
	}
	return s.groups.GetHostGroup(ctx, principal.WorkspaceID, ref)
}

func (s *ManagedResourceService) ListHostGroups(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.HostGroup], error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	if s.groups == nil {
		return nil, errNoHostGroups
	}
	limit = resource.PageLimit(limit)
	groups, err := s.groups.ListHostGroups(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.HostGroup]{Items: groups}
	if len(groups) == limit {
		page.NextCursor = string(groups[len(groups)-1].ID)
	}
	return page, nil
}

func (s *ManagedResourceService) UpdateHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64, spec resource.HostGroupSpec) (*resource.HostGroup, error) {
	if err := authorizeManagedHost(principal); err != nil {
		return nil, err
	}
	if err := s.checkGroupSelector(spec); err != nil {
		return nil, err
	}
	return s.groups.UpdateHostGroup(ctx, principal.WorkspaceID, id, expected, spec, time.Now().UTC())
}

func (s *ManagedResourceService) DeleteHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error {
	if err := authorizeManagedHost(principal); err != nil {
		return err
	}
	if s.groups == nil {
		return errNoHostGroups
	}
	return s.groups.DeleteHostGroup(ctx, principal.WorkspaceID, id, expected)
}
