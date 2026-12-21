package service

import (
	"context"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// requireInEnvironments is the one server check "may this principal do
// permission in environment X" for every environment a call touches (ADR-111
// §7). It refuses the whole call when any is missing and names every missing
// environment (§4); nothing is skipped. An environment ID of 0 is judged by
// the workspace role alone.
func requireInEnvironments(ctx context.Context, environments EnvironmentNames, principal domain.Principal, permission domain.Permission, ids ...int) error {
	missing := principal.MissingEnvironments(permission, ids...)
	if len(missing) == 0 {
		return nil
	}
	names := make(map[int]string, len(missing))
	if environments != nil {
		list, err := environments.ListEnvironments(ctx, principal.WorkspaceID)
		if err != nil {
			return err
		}
		for _, environment := range list {
			names[environment.ID] = environment.Name
		}
	}
	out := make([]string, len(missing))
	for i, id := range missing {
		switch name := names[id]; {
		case name != "":
			out[i] = name
		case id == 0:
			out[i] = domain.DefaultEnvironmentName
		default:
			out[i] = fmt.Sprintf("environment %d", id)
		}
	}
	return &domain.EnvironmentRoleError{Names: out, Permission: permission}
}

// requireIn is requireInEnvironments for the inventory scope.
func (s *inventoryScope) requireIn(ctx context.Context, principal domain.Principal, permission domain.Permission, ids ...int) error {
	return requireInEnvironments(ctx, s.environments, principal, permission, ids...)
}

// requireHostIn needs permission in the environment host id is in, plus extra
// (a move target). An unknown host is reported as such.
func (s *inventoryScope) requireHostIn(ctx context.Context, principal domain.Principal, permission domain.Permission, id resource.ID, extra ...int) error {
	if !principal.Scoped() && principal.Role.Allows(permission) {
		return nil // an environment role only raises: skip the lookup
	}
	host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, id)
	if err != nil {
		return err
	}
	if !principal.SeesEnvironment(host.Metadata.EnvironmentID) {
		return resource.ErrHostNotFound
	}
	return s.requireIn(ctx, principal, permission, append(extra, host.Metadata.EnvironmentID)...)
}
