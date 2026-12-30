package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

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

// sameActor reports whether principal is the person who saved or started
// something (ADR-112 §2, §3), also when they did it with an API token and are
// signed in now: their own token's work is theirs to stop. A token limited to
// some environments stands only for itself.
func sameActor(principal domain.Principal, userID, tokenID int) bool {
	return principal.UserID == userID && (!principal.Scoped() || principal.APITokenID == tokenID)
}

// requireStoredWork is the check for changing or stopping saved work (a
// schedule, an assignment) by what it acts on today (ADR-112 §2), for anyone but
// its last saver (sameActor), who may while they hold the rights somewhere. They
// need permissions in every environment of environmentIDs, the stored targets as
// they resolve now. With none (the rule matches nothing, or cannot be resolved)
// only the workspace role counts.
func (s *actorDirectory) requireStoredWork(ctx context.Context, principal domain.Principal,
	environmentIDs []int, permissions ...domain.Permission) error {
	for _, permission := range permissions {
		if len(environmentIDs) == 0 {
			if !principal.Role.Allows(permission) {
				return domain.ErrPermissionDenied
			}
			continue
		}
		var environments EnvironmentNames
		if s != nil {
			environments = s.environments
		}
		if err := requireInEnvironments(ctx, environments, principal, permission, environmentIDs...); err != nil {
			return err
		}
	}
	return nil
}

// hostEnvironments lists the environments of the hosts that still exist.
func (s *actorDirectory) hostEnvironments(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []resource.ID) ([]int, error) {
	if s.hosts == nil {
		return nil, nil
	}
	found, err := s.hosts.HostEnvironments(ctx, workspaceID, hostIDs)
	if err != nil {
		return nil, err
	}
	return presentEnvironments(found, hostIDs), nil
}

// environmentNamed returns the ID of the environment with this name, ignoring
// case, or 0. For a token limited to some environments the others do not exist
// (ADR-111 §5).
func (s *targetResolver) environmentNamed(ctx context.Context, principal domain.Principal, name string) (int, error) {
	if s.environments == nil {
		return 0, nil
	}
	list, err := s.environments.ListEnvironments(ctx, principal.WorkspaceID)
	if err != nil {
		return 0, err
	}
	for _, environment := range list {
		if strings.EqualFold(environment.Name, name) && principal.SeesEnvironment(environment.ID) {
			return environment.ID, nil
		}
	}
	return 0, nil
}

// ruleEnvironments lists the environments of the hosts rule matches now, over
// every host. A rule that cannot be resolved (a deleted group) has none; a
// failed read is an error.
func (s *targetResolver) ruleEnvironments(ctx context.Context, workspaceID domain.WorkspaceID, rule domain.TargetRule) ([]int, error) {
	set, err := s.resolveTargets(ctx, workspaceID, rule)
	if errors.Is(err, domain.ErrInvalidInput) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]int, len(set.Matched))
	for i := range set.Matched {
		out[i] = set.Matched[i].Metadata.EnvironmentID
	}
	return out, nil
}

// requireStopWork is the check for stopping or resuming a run by the hosts it
// acts on now (ADR-112 §3). The caller has checked that principal holds
// permission somewhere. Whoever started the run may stop it (started);
// anyone else needs permission in the environment of every host that still
// exists. With none left only the starter and the workspace role count. A
// limited token keeps the workspace role: the routes stay closed to it.
func requireStopWork(ctx context.Context, environments EnvironmentNames, hosts resource.HostStore, principal domain.Principal,
	started bool, hostIDs []resource.ID, permission domain.Permission) error {
	if started {
		return nil
	}
	if principal.Scoped() || hosts == nil {
		if principal.Role.Allows(permission) {
			return nil
		}
		return domain.ErrPermissionDenied
	}
	found, err := hosts.HostEnvironments(ctx, principal.WorkspaceID, hostIDs)
	if err != nil {
		return err
	}
	ids := presentEnvironments(found, hostIDs)
	if len(ids) == 0 {
		if principal.Role.Allows(permission) {
			return nil
		}
		return domain.ErrPermissionDenied
	}
	return requireInEnvironments(ctx, environments, principal, permission, ids...)
}

// presentEnvironments lists, in the order of hostIDs, the environment of every
// Host that found has; a Host that is gone adds nothing.
func presentEnvironments(found map[resource.ID]int, hostIDs []resource.ID) []int {
	out := make([]int, 0, len(hostIDs))
	for _, id := range hostIDs {
		if environment, ok := found[id]; ok {
			out = append(out, environment)
		}
	}
	return out
}
