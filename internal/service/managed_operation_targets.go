package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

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
	return s.buildTargets(ctx, &targetCaller{principal: principal}, principal.WorkspaceID, hostIDs, connectors)
}

func (s *operationBuilder) buildTargets(ctx context.Context, caller *targetCaller, workspaceID domain.WorkspaceID, hostIDs []resource.ID, connectors []resource.ConnectorKind) ([]resource.OperationTargetSpec, error) {
	targets := make([]resource.OperationTargetSpec, 0, len(hostIDs))
	found, environmentIDs, err := s.readTargetHosts(ctx, caller, workspaceID, hostIDs)
	if err != nil {
		return nil, err
	}
	// Before the hosts' own state is judged: who may run comes first.
	if caller != nil {
		if err := caller.requireRun(ctx, s.scope.environments, environmentIDs); err != nil {
			return nil, err
		}
	}
	if err := reachable(found); err != nil {
		return nil, err
	}
	var shared []string
	for _, host := range found {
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
		if shared, err = s.noteTwoMachines(ctx, shared, workspaceID, host, revision.Spec.Connector); err != nil {
			return nil, err
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation, DisplayName: host.Metadata.Name,
			AccessProfileID: profile.ID, AccessProfileRevision: profile.CurrentRevision})
	}
	// Checked once the host set is known to be valid.
	if err := s.scope.guardEnvironments(ctx, workspaceID, environmentIDs...); err != nil {
		return nil, err
	}
	if len(shared) > 0 {
		return nil, fmt.Errorf("%w: %s; nothing is sent to it until an owner has settled it: machinarchy hosts enroll %s installs the agent anew on the right machine (where the installer keeps the agent's state file, delete it first)",
			resource.ErrAgentOnTwoMachines, someHosts(shared), shared[0])
	}
	return targets, nil
}

// noteTwoMachines adds the host's name to shared when two machines use the
// identity of its agent (ADR-134 §2). A host with no agent is not in that state.
func (s *operationBuilder) noteTwoMachines(ctx context.Context, shared []string, workspaceID domain.WorkspaceID, host *resource.Host,
	connector resource.ConnectorKind) ([]string, error) {
	if s.agents == nil || connector != resource.ConnectorAgent {
		return shared, nil
	}
	agent, err := s.agents.HostAgent(ctx, workspaceID, string(host.Metadata.ID))
	if errors.Is(err, resource.ErrHostNotBound) {
		return shared, nil
	}
	if err != nil {
		return nil, err
	}
	if agent.SharedSince != nil {
		shared = append(shared, host.Metadata.Name)
	}
	return shared, nil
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
// maxNamedHosts bounds how many hosts a refusal names.
const maxNamedHosts = 3

// reachable refuses hosts that are being removed or have no access entry, and
// names them. The caller may see every one of them.
func reachable(hosts []*resource.Host) error {
	var removed, without []string
	for _, host := range hosts {
		switch {
		case host.Spec.Presence != resource.PresenceManaged:
			removed = append(removed, host.Metadata.Name)
		case host.Spec.AccessProfileID == "":
			without = append(without, host.Metadata.Name)
		}
	}
	if len(removed) > 0 {
		return fmt.Errorf("%w: removed from the inventory: %s", resource.ErrInvalidResource, someHosts(removed))
	}
	if len(without) > 0 {
		return fmt.Errorf("%w: no access entry, so nothing can reach it: %s; put access: NAME for the host into an import file and import it", resource.ErrInvalidResource, someHosts(without))
	}
	return nil
}

func someHosts(names []string) string {
	if more := len(names) - maxNamedHosts; more > 0 {
		return fmt.Sprintf("%s and %d more", strings.Join(names[:maxNamedHosts], ", "), more)
	}
	return strings.Join(names, ", ")
}

func (s *operationBuilder) readTargetHosts(ctx context.Context, caller *targetCaller, workspaceID domain.WorkspaceID, hostIDs []resource.ID) ([]*resource.Host, []int, error) {
	found := make([]*resource.Host, 0, len(hostIDs))
	environmentIDs := make([]int, 0, len(hostIDs))
	for _, id := range hostIDs {
		host, err := s.hosts.GetHost(ctx, workspaceID, id)
		if err != nil {
			return nil, nil, err
		}
		if caller != nil && !caller.principal.SeesEnvironment(host.Metadata.EnvironmentID) {
			return nil, nil, resource.ErrHostNotFound
		}
		environmentIDs = append(environmentIDs, host.Metadata.EnvironmentID)
		found = append(found, host)
	}
	return found, environmentIDs, nil
}
