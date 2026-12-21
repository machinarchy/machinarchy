package service

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// operationTargets snapshots the hosts and their current Access Profile
// revisions; every host must use one of the given connectors, the first of
// which decides what a refusal says.
func (s *operationBuilder) operationTargets(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []resource.ID, connectors ...resource.ConnectorKind) ([]resource.OperationTargetSpec, error) {
	return s.buildTargets(ctx, nil, workspaceID, hostIDs, connectors)
}

// operationTargetsFor is operationTargets for a caller: it also needs runs:execute
// in the environment of every host, and refuses the whole run naming each
// environment that is missing (ADR-111 §4). Hosts are never skipped.
func (s *operationBuilder) operationTargetsFor(ctx context.Context, principal domain.Principal, hostIDs []resource.ID, connectors ...resource.ConnectorKind) ([]resource.OperationTargetSpec, error) {
	return s.buildTargets(ctx, &principal, principal.WorkspaceID, hostIDs, connectors)
}

func (s *operationBuilder) buildTargets(ctx context.Context, caller *domain.Principal, workspaceID domain.WorkspaceID, hostIDs []resource.ID, connectors []resource.ConnectorKind) ([]resource.OperationTargetSpec, error) {
	targets := make([]resource.OperationTargetSpec, 0, len(hostIDs))
	found, environmentIDs, err := s.readTargetHosts(ctx, caller, workspaceID, hostIDs)
	if err != nil {
		return nil, err
	}
	// Before the hosts' own state is judged: who may run comes first.
	if caller != nil {
		if err := s.scope.requireIn(ctx, *caller, domain.PermissionRunsExecute, environmentIDs...); err != nil {
			return nil, err
		}
	}
	for _, host := range found {
		if host.Spec.Presence != resource.PresenceManaged || host.Spec.AccessProfileID == "" {
			return nil, resource.ErrInvalidResource
		}
		profile, err := s.profiles.GetAccessProfile(ctx, workspaceID, host.Spec.AccessProfileID)
		// A storage failure is not a refusal: a scheduled firing retries it.
		if err != nil && !errors.Is(err, resource.ErrAccessProfileNotFound) {
			return nil, err
		}
		if err != nil || profile.DeletedAt != nil {
			return nil, resource.ErrAccessProfileNotFound
		}
		revision, err := s.profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision)
		if err != nil && !errors.Is(err, resource.ErrAccessProfileNotFound) {
			return nil, err
		}
		if err != nil || !revision.Spec.Enabled {
			return nil, resource.ErrInvalidResource
		}
		if !slices.Contains(connectors, revision.Spec.Connector) {
			if connectors[0] == resource.ConnectorAgent {
				return nil, fmt.Errorf("%w: host %s uses the %s connector; capabilities need an agent host", domain.ErrInvalidInput, host.Metadata.Name, revision.Spec.Connector)
			}
			return nil, fmt.Errorf("%w: host %s uses the %s connector; run a capability on it instead", domain.ErrInvalidInput, host.Metadata.Name, revision.Spec.Connector)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation, DisplayName: host.Metadata.Name,
			AccessProfileID: profile.ID, AccessProfileRevision: profile.CurrentRevision})
	}
	// Checked once the host set is known to be valid.
	if err := s.scope.guardEnvironments(ctx, workspaceID, environmentIDs...); err != nil {
		return nil, err
	}
	return targets, nil
}

// authorizeHostWrite is the first gate of a Host change: inventory write in at
// least one environment. The call then needs it in each environment it
// touches (ADR-111 §2, §4), which inventoryScope.requireIn decides.
func authorizeHostWrite(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 || !principal.AllowsSomewhere(domain.PermissionInventoryWrite) {
		return domain.ErrPermissionDenied
	}
	return nil
}

// readTargetHosts loads the hosts of a run. A scoped token's other
// environments do not exist for it (ADR-111 §5), so such a host is not found.
func (s *operationBuilder) readTargetHosts(ctx context.Context, caller *domain.Principal, workspaceID domain.WorkspaceID, hostIDs []resource.ID) ([]*resource.Host, []int, error) {
	found := make([]*resource.Host, 0, len(hostIDs))
	environmentIDs := make([]int, 0, len(hostIDs))
	for _, id := range hostIDs {
		host, err := s.hosts.GetHost(ctx, workspaceID, id)
		if err != nil {
			return nil, nil, err
		}
		if caller != nil && !caller.SeesEnvironment(host.Metadata.EnvironmentID) {
			return nil, nil, resource.ErrHostNotFound
		}
		environmentIDs = append(environmentIDs, host.Metadata.EnvironmentID)
		found = append(found, host)
	}
	return found, environmentIDs, nil
}
