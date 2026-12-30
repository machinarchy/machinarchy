package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// PreviewRun is PreviewTargets for a task: for a program it names apart the
// hosts that cannot run one.
func (s *HostService) PreviewRun(ctx context.Context, principal domain.Principal, rule domain.TargetRule, task string) (*resource.HostTargetSet, error) {
	definition, err := resource.TaskSpec{Name: task}.Definition()
	if err != nil {
		return nil, err
	}
	set, err := s.PreviewTargets(ctx, principal, rule)
	if err != nil || !definition.Command {
		return set, err
	}
	return set, leaveOutHosts(ctx, s.profiles, principal.WorkspaceID, set)
}

// leaveOutHosts takes out of set the hosts that are reached in a way which runs
// no programs. Every other fault of a host (removed, no access entry, a
// disabled one) keeps it in the set, so that the run is refused for it.
func leaveOutHosts(ctx context.Context, profiles resource.AccessProfileRepository, workspaceID domain.WorkspaceID, set *resource.HostTargetSet) error {
	agent := map[resource.ID]bool{} // by Access Profile
	reasons := map[resource.ID]string{}
	for _, host := range set.Matched {
		id := host.Spec.AccessProfileID
		if host.Spec.Presence != resource.PresenceManaged || id == "" {
			continue
		}
		reached, known := agent[id]
		if !known {
			var err error
			if reached, err = reachedByAgent(ctx, profiles, workspaceID, id); err != nil {
				return err
			}
			agent[id] = reached
		}
		if reached {
			reasons[host.Metadata.ID] = resource.LeftOutAgent
		}
	}
	if len(reasons) > resource.MaxLeftOutHosts {
		return fmt.Errorf("%w: %d of the hosts cannot run programs, and a run leaves out at most %d; narrow the targets",
			domain.ErrInvalidInput, len(reasons), resource.MaxLeftOutHosts)
	}
	set.LeaveOut(reasons)
	return nil
}

func reachedByAgent(ctx context.Context, profiles resource.AccessProfileRepository, workspaceID domain.WorkspaceID, id resource.ID) (bool, error) {
	profile, err := profiles.GetAccessProfile(ctx, workspaceID, id)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return false, nil
	}
	if err != nil || profile.DeletedAt != nil {
		return false, err
	}
	revision, err := profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return revision.Spec.Enabled && revision.Spec.Connector == resource.ConnectorAgent, nil
}

// ruleHostsSkipping is ruleHosts for a program whose caller asked to leave out
// the hosts that cannot run it. The caller must name the preview it saw, which
// covers what runs and what does not.
func (s *targetResolver) ruleHostsSkipping(ctx context.Context, profiles resource.AccessProfileRepository, principal domain.Principal,
	rule domain.TargetRule, expectTargetsHash string) ([]resource.ID, []resource.LeftOutHost, error) {
	if expectTargetsHash == "" {
		return nil, nil, fmt.Errorf("%w: skipUnsupported needs expectTargetsHash from a preview of the task, which names the hosts left out", domain.ErrInvalidInput)
	}
	set, err := s.ruleSet(ctx, principal, rule, expectTargetsHash, func(set *resource.HostTargetSet) error {
		return leaveOutHosts(ctx, profiles, principal.WorkspaceID, set)
	})
	if err != nil {
		return nil, nil, err
	}
	return hostIDsOf(set.Matched), set.LeftOut, nil
}

// withVisibleLeftOut is op for a token limited to some environments without
// the left-out hosts of others, which do not exist for it (ADR-111 §5).
func (s *OperationService) withVisibleLeftOut(ctx context.Context, principal domain.Principal, op *resource.Operation) (*resource.Operation, error) {
	if !principal.Scoped() || len(op.Spec.LeftOut) == 0 {
		return op, nil
	}
	ids := make([]resource.ID, len(op.Spec.LeftOut))
	for i, left := range op.Spec.LeftOut {
		ids[i] = left.HostID
	}
	hosts := newHostEnvironments(s.scope)
	if err := hosts.load(ctx, principal.WorkspaceID, ids); err != nil {
		return nil, err
	}
	visible := make([]resource.LeftOutHost, 0, len(op.Spec.LeftOut))
	for _, left := range op.Spec.LeftOut {
		environmentID, found, err := hosts.of(ctx, principal.WorkspaceID, left.HostID)
		if err != nil {
			return nil, err
		}
		if found && principal.SeesEnvironment(environmentID) {
			visible = append(visible, left)
		}
	}
	shown := *op
	shown.Spec.LeftOut = visible
	return &shown, nil
}
