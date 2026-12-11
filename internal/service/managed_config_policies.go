package service

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Config Policies (ADR-089 §5). Reading needs inventory:read. Creating,
// publishing and deleting need an owner's session, not an API token: the rules
// are meant to limit what others change. The store audits every write.

var (
	errNoConfigPolicies          = fmt.Errorf("%w: this server stores no config policies", domain.ErrInvalidInput)
	errConfigPolicyOwnerRequired = fmt.Errorf("%w: a workspace owner session is required to change a config policy", domain.ErrPermissionDenied)
)

// authorizeConfigPolicyRead authorizes before anything is read, so a caller
// without permission learns nothing.
func (s *ManagedResourceService) authorizeConfigPolicyRead(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.Role.Allows(domain.PermissionInventoryRead) {
		return domain.ErrPermissionDenied
	}
	if s.configPolicies == nil {
		return errNoConfigPolicies
	}
	return nil
}

func (s *ManagedResourceService) authorizeConfigPolicyWrite(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return domain.ErrPermissionDenied
	}
	if principal.Role != domain.RoleOwner || principal.APITokenID != 0 {
		return errConfigPolicyOwnerRequired
	}
	if s.configPolicies == nil {
		return errNoConfigPolicies
	}
	return nil
}

// CreateConfigPolicy stores a Config Policy with its first revision.
func (s *ManagedResourceService) CreateConfigPolicy(ctx context.Context, principal domain.Principal, name string, document []byte) (*resource.ConfigPolicy, error) {
	if err := s.authorizeConfigPolicyWrite(principal); err != nil {
		return nil, err
	}
	parsed, err := s.parseConfigPolicy(ctx, principal.WorkspaceID, document)
	if err != nil {
		return nil, err
	}
	policy, first, err := resource.NewConfigPolicy(principal.WorkspaceID, name, parsed, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.configPolicies.CreateConfigPolicy(ctx, policy, first); err != nil {
		return nil, err
	}
	return policy, nil
}

// PublishConfigPolicyRevision adds the revision after expected, the latest the
// caller saw.
func (s *ManagedResourceService) PublishConfigPolicyRevision(ctx context.Context, principal domain.Principal, id resource.ID,
	expected uint64, document []byte) (*resource.ConfigPolicyRevision, error) {
	if err := s.authorizeConfigPolicyWrite(principal); err != nil {
		return nil, err
	}
	policy, err := s.configPolicies.GetConfigPolicy(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if expected != policy.LatestRevision {
		return nil, resource.ErrConflict
	}
	parsed, err := s.parseConfigPolicy(ctx, principal.WorkspaceID, document)
	if err != nil {
		return nil, err
	}
	revision := resource.NewConfigPolicyRevision(principal.WorkspaceID, policy.ID, expected+1, parsed, principal.UserID, time.Now().UTC())
	if err := s.configPolicies.PublishConfigPolicyRevision(ctx, revision); err != nil {
		return nil, err
	}
	return revision, nil
}

// DeleteConfigPolicy removes a Config Policy whose latest revision is latest.
func (s *ManagedResourceService) DeleteConfigPolicy(ctx context.Context, principal domain.Principal, id resource.ID, latest uint64) error {
	if err := s.authorizeConfigPolicyWrite(principal); err != nil {
		return err
	}
	return s.configPolicies.DeleteConfigPolicy(ctx, principal.WorkspaceID, id, latest)
}

// GetConfigPolicy finds a Config Policy by ID or name.
func (s *ManagedResourceService) GetConfigPolicy(ctx context.Context, principal domain.Principal, ref string) (*resource.ConfigPolicy, error) {
	if err := s.authorizeConfigPolicyRead(principal); err != nil {
		return nil, err
	}
	return s.configPolicies.GetConfigPolicy(ctx, principal.WorkspaceID, ref)
}

func (s *ManagedResourceService) ListConfigPolicies(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.ConfigPolicy], error) {
	if err := s.authorizeConfigPolicyRead(principal); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.configPolicies.ListConfigPolicies(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.ConfigPolicy]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

// GetConfigPolicyRevision returns one revision of the Config Policy ref names.
func (s *ManagedResourceService) GetConfigPolicyRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.ConfigPolicyRevision, error) {
	policy, err := s.GetConfigPolicy(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	return s.configPolicies.GetConfigPolicyRevision(ctx, principal.WorkspaceID, policy.ID, number)
}

// ListConfigPolicyRevisions lists revisions without their documents.
func (s *ManagedResourceService) ListConfigPolicyRevisions(ctx context.Context, principal domain.Principal, ref string,
	after uint64, limit int) (*resource.Page[resource.ConfigPolicyRevision], error) {
	policy, err := s.GetConfigPolicy(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.configPolicies.ListConfigPolicyRevisions(ctx, principal.WorkspaceID, policy.ID, after, limit)
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].Document = nil
	}
	page := &resource.Page[resource.ConfigPolicyRevision]{Items: found}
	if len(found) == limit {
		page.NextCursor = fmt.Sprint(found[len(found)-1].Number)
	}
	return page, nil
}
