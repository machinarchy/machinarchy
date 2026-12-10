package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Host Relationships (ADR-091 §2): reading needs inventory:read, writing
// inventory:write.

var errNoHostRelationships = fmt.Errorf("%w: this server stores no host relationships", domain.ErrInvalidInput)

// HostRelationshipEndSpec is one end as a caller writes it: Host is a name or
// an ID.
type HostRelationshipEndSpec struct {
	Host    string `json:"host"`
	Service string `json:"service,omitempty"`
}

// CreateHostRelationship declares that from depends on to.
func (s *ManagedResourceService) CreateHostRelationship(ctx context.Context, principal domain.Principal, from, to HostRelationshipEndSpec) (*resource.HostRelationship, error) {
	if err := authorizeManagedHost(principal); err != nil {
		return nil, err
	}
	if s.relationships == nil {
		return nil, errNoHostRelationships
	}
	var ends [2]resource.HostRelationshipEnd
	for i, spec := range []HostRelationshipEndSpec{from, to} {
		id, err := s.hostByRef(ctx, principal.WorkspaceID, spec.Host)
		if err != nil {
			return nil, err
		}
		ends[i] = resource.HostRelationshipEnd{HostID: id, Service: spec.Service}
	}
	relationship, err := resource.NewHostRelationship(principal.WorkspaceID, ends[0], ends[1], principal.UserID, time.Now().UTC())
	if err != nil {
		// The shape errors name no stored data, so the caller may read them.
		return nil, fmt.Errorf("%w: %w", domain.ErrInvalidInput, err)
	}
	if err := s.relationships.CreateHostRelationship(ctx, relationship); err != nil {
		return nil, err
	}
	return relationship, nil
}

// ListHostRelationships returns those naming the Host given by name or ID, or
// all when hostRef is empty.
func (s *ManagedResourceService) ListHostRelationships(ctx context.Context, principal domain.Principal, hostRef string, after resource.ID, limit int) (*resource.Page[resource.HostRelationship], error) {
	if err := authorizeRead(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	if s.relationships == nil {
		return nil, errNoHostRelationships
	}
	var hostID resource.ID
	if hostRef != "" {
		var err error
		if hostID, err = s.hostByRef(ctx, principal.WorkspaceID, hostRef); err != nil {
			return nil, err
		}
	}
	limit = resource.PageLimit(limit)
	found, err := s.relationships.ListHostRelationships(ctx, principal.WorkspaceID, hostID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.HostRelationship]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

func (s *ManagedResourceService) DeleteHostRelationship(ctx context.Context, principal domain.Principal, id resource.ID) error {
	if err := authorizeManagedHost(principal); err != nil {
		return err
	}
	if s.relationships == nil {
		return errNoHostRelationships
	}
	return s.relationships.DeleteHostRelationship(ctx, principal.WorkspaceID, id)
}

// hostByRef finds one Host of the workspace by ID or name (ignoring case). An
// ID wins over a Host that has it as its name.
func (s *ManagedResourceService) hostByRef(ctx context.Context, workspaceID int, ref string) (resource.ID, error) {
	if strings.TrimSpace(ref) == "" {
		return "", fmt.Errorf("%w: each end of a host relationship needs a host", domain.ErrInvalidInput)
	}
	hosts, err := s.hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: workspaceID, Lookup: []string{ref}, Limit: resource.MaxPageSize})
	if err != nil {
		return "", err
	}
	for _, host := range hosts {
		if string(host.Metadata.ID) == ref {
			return host.Metadata.ID, nil
		}
	}
	switch len(hosts) {
	case 0:
		return "", resource.ErrHostNotFound
	case 1:
		return hosts[0].Metadata.ID, nil
	default:
		return "", fmt.Errorf("%w: more than one Host has this name; use its ID", domain.ErrInvalidInput)
	}
}
