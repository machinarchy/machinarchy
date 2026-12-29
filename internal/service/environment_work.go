package service

import (
	"context"
	"errors"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Work that a role in one environment covers (ADR-131 §2): configurations,
// plans, applies, rollouts, pauses, and what commands printed.

// worksSomewhere reports whether principal holds permission in one environment
// at least. A token limited to environments gets nothing new: its workspace
// role decides, as before.
func worksSomewhere(principal domain.Principal, permission domain.Permission) bool {
	if principal.Scoped() {
		return principal.Role.Allows(permission)
	}
	return principal.AllowsSomewhere(permission)
}

// requireOnHosts needs permission in the environment that every one of hostIDs
// is in now, unless the workspace role has it. Nothing is skipped: the refusal
// names every environment that is missing, and a host that is gone, like no
// host at all, is for the workspace role alone.
func requireOnHosts(ctx context.Context, environments EnvironmentNames, hosts resource.HostStore, principal domain.Principal,
	permission domain.Permission, hostIDs []resource.ID) error {
	if principal.Role.Allows(permission) {
		return nil
	}
	if !worksSomewhere(principal, permission) || hosts == nil || len(hostIDs) == 0 {
		return domain.ErrPermissionDenied
	}
	ids := make([]int, len(hostIDs))
	for i, id := range hostIDs {
		host, err := hosts.GetHost(ctx, principal.WorkspaceID, id)
		if errors.Is(err, resource.ErrHostNotFound) {
			return domain.ErrPermissionDenied
		}
		if err != nil {
			return err
		}
		ids[i] = host.Metadata.EnvironmentID
	}
	return requireInEnvironments(ctx, environments, principal, permission, ids...)
}

// mayOnHosts is requireOnHosts for an answer that only leaves its details out.
// A failed read is an error, never a no.
func mayOnHosts(ctx context.Context, environments EnvironmentNames, hosts resource.HostStore, principal domain.Principal,
	permission domain.Permission, hostIDs []resource.ID) (bool, error) {
	err := requireOnHosts(ctx, environments, hosts, principal, permission, hostIDs)
	if errors.Is(err, domain.ErrPermissionDenied) {
		return false, nil
	}
	return err == nil, err
}

// planHostIDs are all the hosts of a plan, also those that it left out.
func planHostIDs(plan *resource.ConfigPlan) []resource.ID {
	ids := make([]resource.ID, len(plan.Hosts))
	for i := range plan.Hosts {
		ids[i] = plan.Hosts[i].Target.HostID
	}
	return ids
}

// runsOnPlan reports whether principal may run commands on every host of plan,
// which is what shows the changes that it found.
func (s *configReader) runsOnPlan(ctx context.Context, principal domain.Principal, plan *resource.ConfigPlan) (bool, error) {
	return mayOnHosts(ctx, s.scope.environments, s.scope.hosts, principal, domain.PermissionRunsExecute, planHostIDs(plan))
}

// requirePlannable is the check of whoever asks for a plan: the rights in the
// environment of every matched Host, before anything is stored or sent.
func (s *ConfigPlanService) requirePlannable(principal domain.Principal) func(context.Context, []resource.Host) error {
	return func(ctx context.Context, matched []resource.Host) error {
		environments := make([]int, len(matched))
		for i := range matched {
			environments[i] = matched[i].Metadata.EnvironmentID
		}
		for _, permission := range []domain.Permission{domain.PermissionInventoryWrite, domain.PermissionRunsExecute} {
			if principal.Role.Allows(permission) {
				continue
			}
			if err := s.reader.scope.requireIn(ctx, principal, permission, environments...); err != nil {
				return err
			}
		}
		return nil
	}
}

// redactConfigPlan keeps statuses and error classes (ADR-078 §3).
func redactConfigPlan(view *ConfigPlanView) {
	view.Hash = ""
	for i := range view.Hosts {
		for j := range view.Hosts[i].Items {
			item := &view.Hosts[i].Items[j]
			item.Changes, item.Fingerprint, item.Truncated = nil, "", false
			if item.Error != nil {
				item.Error = &configv1.ItemError{Class: item.Error.Class}
			}
		}
	}
}

// authorizeConfigurationWork is authorizeConfigurations for work that a role in
// one environment covers. The caller then checks the environments it touches.
func (s *configReader) authorizeConfigurationWork(principal domain.Principal, permissions ...domain.Permission) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return domain.ErrPermissionDenied
	}
	for _, permission := range permissions {
		if !worksSomewhere(principal, permission) {
			return domain.ErrPermissionDenied
		}
	}
	if s.configurations == nil {
		return errNoConfigurations
	}
	return nil
}
