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
func (s *HostGroupService) checkGroupSelector(spec resource.HostGroupSpec) error {
	if s.store == nil {
		return errNoHostGroups
	}
	if strings.TrimSpace(spec.Selector) == "" {
		return nil
	}
	selector, err := domain.ParseSelector(spec.Selector)
	if err != nil {
		return err
	}
	return s.targets.checkHostSelector(selector)
}

func (s *HostGroupService) CreateHostGroup(ctx context.Context, principal domain.Principal, name string, spec resource.HostGroupSpec) (*resource.HostGroup, error) {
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
	if err := s.store.CreateHostGroup(ctx, group, spec.Includes); err != nil {
		return nil, err
	}
	return group, nil
}

// GetHostGroup finds a group by ID or name.
func (s *HostGroupService) GetHostGroup(ctx context.Context, principal domain.Principal, ref string) (*resource.HostGroup, error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, errNoHostGroups
	}
	return s.store.GetHostGroup(ctx, principal.WorkspaceID, ref)
}

func (s *HostGroupService) ListHostGroups(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.HostGroup], error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	if s.store == nil {
		return nil, errNoHostGroups
	}
	limit = resource.PageLimit(limit)
	groups, err := s.store.ListHostGroups(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.HostGroup]{Items: groups}
	if len(groups) == limit {
		page.NextCursor = string(groups[len(groups)-1].ID)
	}
	return page, nil
}

func (s *HostGroupService) UpdateHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64, spec resource.HostGroupSpec) (*resource.HostGroup, error) {
	if err := authorizeManagedHost(principal); err != nil {
		return nil, err
	}
	if err := s.checkGroupSelector(spec); err != nil {
		return nil, err
	}
	return s.store.UpdateHostGroup(ctx, resource.UpdateHostGroupCommand{
		WorkspaceID:      principal.WorkspaceID,
		ID:               id,
		ExpectedRevision: expected,
		Spec:             spec,
		Now:              time.Now().UTC(),
	})
}

func (s *HostGroupService) DeleteHostGroup(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error {
	if err := authorizeManagedHost(principal); err != nil {
		return err
	}
	if s.store == nil {
		return errNoHostGroups
	}
	return s.store.DeleteHostGroup(ctx, principal.WorkspaceID, id, expected)
}
