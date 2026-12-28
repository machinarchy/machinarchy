package service

import (
	"errors"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// among gives the IDs of those of hosts that rule reaches. A rule that this
// server can no longer evaluate reaches none.
func (r *importRun) among(rule domain.TargetRule, hosts []resource.Host) (map[resource.ID]bool, error) {
	matched := map[resource.ID]bool{}
	if len(hosts) == 0 {
		return matched, nil
	}
	set, err := r.targets.resolveAmong(r.ctx, r.principal.WorkspaceID, rule, hosts, r.envNames())
	if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, resource.ErrInvalidResource) || errors.Is(err, resource.ErrHostGroupNotFound) {
		return matched, nil
	}
	if err != nil {
		return nil, err
	}
	for i := range set.Matched {
		matched[set.Matched[i].Metadata.ID] = true
	}
	return matched, nil
}

func (r *importRun) envNames() map[int]string {
	names := make(map[int]string, len(r.envs))
	for _, environment := range r.envs {
		names[environment.ID] = environment.Name
	}
	return names
}

// newlyReached names the hosts of the file that rule reaches now and did not
// before. A host that got another address or access counts as another one.
func (r *importRun) newlyReached(rule domain.TargetRule) ([]string, error) {
	var before, after []resource.Host
	for _, host := range r.hosts {
		if host.before == host.after {
			continue
		}
		after = append(after, *host.after)
		if host.before != nil && !credentialBindingChanged(host.before.Spec, host.after.Spec) {
			before = append(before, *host.before)
		}
	}
	then, err := r.among(rule, before)
	if err != nil {
		return nil, err
	}
	now, err := r.among(rule, after)
	if err != nil {
		return nil, err
	}
	var names []string
	for i := range after {
		if id := after[i].Metadata.ID; now[id] && !then[id] {
			names = append(names, after[i].Metadata.Name)
		}
	}
	return names, nil
}

// afterwards lists what acts by itself once the file is saved.
func (r *importRun) afterwards() error {
	add := func(kind, name string, rule domain.TargetRule) error {
		hosts, err := r.newlyReached(rule)
		if r.principal.Scoped() {
			name = "" // it may belong to an environment that the token does not see
		}
		if err == nil && len(hosts) > 0 {
			r.result.Afterwards = append(r.result.Afterwards, ImportEffect{Kind: kind, Name: name, Hosts: hosts})
		}
		return err
	}
	for after := resource.ID(""); r.schedules != nil; {
		page, err := r.schedules.ListSchedules(r.ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for i := range page {
			if after = page[i].ID; page[i].Enabled && page[i].Spec.Targets != nil {
				if err := add("schedule", page[i].Name, *page[i].Spec.Targets); err != nil {
					return err
				}
			}
		}
		if len(page) < resource.MaxPageSize {
			break
		}
	}
	return r.enforcedAfterwards(add)
}

// enforcedAfterwards lists the assignments that apply their change by
// themselves.
func (r *importRun) enforcedAfterwards(add func(kind, name string, rule domain.TargetRule) error) error {
	for after := resource.ID(""); ; {
		page, err := r.reader.configurations.ListConfigAssignments(r.ctx, r.principal.WorkspaceID, after, resource.MaxPageSize)
		if err != nil {
			return err
		}
		for i := range page {
			assignment := &page[i]
			if after = assignment.ID; assignment.Mode != resource.ModeEnforce {
				continue
			}
			if slices.ContainsFunc(r.rules, func(rule importedRule) bool { return rule.name == assignment.Name && rule.changed }) {
				r.result.Afterwards = append(r.result.Afterwards, ImportEffect{Kind: ImportAssignment, Name: assignment.Name})
				continue
			}
			if err := add(ImportAssignment, assignment.Name, assignment.Targets); err != nil {
				return err
			}
		}
		if len(page) < resource.MaxPageSize {
			return nil
		}
	}
}

// leftToDo lists what somebody still does by hand for the things of the file.
func (r *importRun) leftToDo() error {
	todo := map[string][]string{}
	hosts := make([]resource.Host, len(r.hosts))
	for i, host := range r.hosts {
		hosts[i] = *host.after
		name := host.after.Metadata.Name
		if host.after.Spec.AccessProfileID == "" {
			todo["access"] = append(todo["access"], name)
			continue
		}
		approve, err := r.needsKeyApproval(host.after)
		if err != nil {
			return err
		}
		if approve {
			todo["trust"] = append(todo["trust"], name)
		}
	}
	configured := map[resource.ID]bool{}
	for _, rule := range r.rules {
		reached, err := r.among(rule.rule, hosts)
		if err != nil {
			return err
		}
		for id := range reached {
			configured[id] = true
		}
		if rule.changed && !rule.waiting && rule.mode == resource.ModeDetect {
			todo["plan"] = append(todo["plan"], rule.name)
		}
	}
	for i := range hosts {
		if !configured[hosts[i].Metadata.ID] || r.executors == nil {
			continue
		}
		found, err := r.executors.GetHostRootExecutor(r.ctx, r.principal.WorkspaceID, hosts[i].Metadata.ID)
		if err != nil && !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
			return err
		}
		if err != nil || found.State != resource.RootExecutorPresent {
			todo["prepare"] = append(todo["prepare"], hosts[i].Metadata.Name)
		}
	}
	for _, kind := range []string{"access", "trust", "prepare", "plan"} {
		if names := todo[kind]; len(names) > 0 {
			r.result.LeftToDo = append(r.result.LeftToDo, ImportTodo{Kind: kind, Names: names})
		}
	}
	return nil
}

// needsKeyApproval reports whether an owner still approves the SSH key of a
// host. Where the policy trusts keys in another way, nobody does.
func (r *importRun) needsKeyApproval(host *resource.Host) (bool, error) {
	if len(host.Spec.AccessTarget.Trust) > 0 {
		return false, nil
	}
	index := slices.IndexFunc(r.profiles, func(profile resource.AccessProfile) bool { return profile.ID == host.Spec.AccessProfileID })
	if index < 0 {
		return false, nil
	}
	profile := r.profiles[index]
	revision, err := r.host.profiles.GetAccessProfileRevision(r.ctx, r.principal.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return false, err
	}
	policy := revision.Spec.EffectiveHostKeyPolicy(r.hostKeyPolicy)
	if policy == resource.HostKeyPolicyTOFU || policy == resource.HostKeyPolicyCA {
		return false, nil
	}
	return revision.Spec.Connector == resource.ConnectorSSH, nil
}
