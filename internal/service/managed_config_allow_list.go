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
	for i := range set.Matched {
		view.Hosts = append(view.Hosts, ConfigAllowListHost{HostID: set.Matched[i].Metadata.ID, Name: set.Matched[i].Metadata.Name})
	}
	return view, nil
}
