package service

import (
	"context"
	"errors"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ConfigAllowListView is what the Hosts of an assignment must allow. Every
// Host needs the same lines, because an assignment pins one revision.
type ConfigAllowListView struct {
	AssignmentID resource.ID `json:"assignmentId"`
	Name         string      `json:"name"`
	Revision     uint64      `json:"revision"`
	// Hosts are those the assignment matches now.
	Hosts []ConfigAllowListHost `json:"hosts"`
	// Lines go into /etc/machinarchy/executor/allow on each Host, written there
	// by its owner. The controller never changes that file for a configuration.
	Lines []string `json:"lines"`
	// UsersWithUnknownGroups are accounts that may lose groups only the Host
	// knows. Each such group also needs a line: config.apply group NAME.
	UsersWithUnknownGroups []string `json:"usersWithUnknownGroups,omitempty"`
}

type ConfigAllowListHost struct {
	HostID resource.ID `json:"hostId"`
	Name   string      `json:"name"`
	// Agent says that the Host has the agent, which hosts prepare does not
	// change: an owner makes a command to paste there (ADR-135 §5).
	Agent bool `json:"agent,omitempty"`
}

// GetConfigAllowList says what the Hosts of an assignment must allow. It reads
// stored documents only and needs what reading the assignment needs.
func (s *ConfigAssignmentService) GetConfigAllowList(ctx context.Context, principal domain.Principal, ref string) (*ConfigAllowListView, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	parsed, err := s.reader.parsedRevision(ctx, principal.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	list, err := parsed.AllowList()
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	set, err := s.targets.resolveTargetsFor(ctx, principal, assignment.Targets)
	if err != nil {
		return nil, err
	}
	view := &ConfigAllowListView{AssignmentID: assignment.ID, Name: assignment.Name, Revision: assignment.Revision,
		Hosts: []ConfigAllowListHost{}, Lines: list.Lines, UsersWithUnknownGroups: list.UsersWithUnknownGroups}
	agents := map[resource.ID]bool{}
	for i := range set.Matched {
		host := &set.Matched[i]
		profile := host.Spec.AccessProfileID
		agent, known := agents[profile]
		if !known && profile != "" {
			if agent, err = usesAgent(ctx, s.profiles, principal.WorkspaceID, profile); err != nil {
				return nil, err
			}
			agents[profile] = agent
		}
		view.Hosts = append(view.Hosts, ConfigAllowListHost{HostID: host.Metadata.ID, Name: host.Metadata.Name, Agent: agent})
	}
	return view, nil
}

// usesAgent says that the access entry reaches its Hosts through the agent. One
// that is gone does not.
func usesAgent(ctx context.Context, profiles resource.AccessProfileRepository, workspaceID domain.WorkspaceID, profileID resource.ID) (bool, error) {
	profile, err := profiles.GetAccessProfile(ctx, workspaceID, profileID)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	revision, err := profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return false, err
	}
	return revision.Spec.Connector == resource.ConnectorAgent, nil
}
