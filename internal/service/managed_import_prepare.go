package service

import (
	"errors"
	"slices"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// leftToPrepare names the hosts that lack a line that an assignment of the file
// needs there, or of which nothing is known (ADR-133 §8). It only tells: the
// host decides what it allows.
func (r *importRun) leftToPrepare(hosts []resource.Host, reaching map[resource.ID][]importedRule) (ImportTodo, error) {
	todo := ImportTodo{Kind: "prepare"}
	if r.executors == nil || r.allowLists == nil {
		return todo, nil
	}
	needed := map[string][]string{}
	assignments, byAgent := map[string]bool{}, map[string]bool{}
	for i := range hosts {
		host := &hosts[i]
		rules := reaching[host.Metadata.ID]
		if len(rules) == 0 {
			continue
		}
		agent, err := r.hasAgent(host)
		if err != nil {
			return todo, err
		}
		seen, err := r.seenList(host)
		if err != nil {
			return todo, err
		}
		lacking, err := r.lackedBy(seen, rules, needed)
		if err != nil {
			return todo, err
		}
		if len(lacking) == 0 {
			continue
		}
		name, among := host.Metadata.Name, assignments
		todo.Names = append(todo.Names, name)
		if agent {
			todo.Agent, among = append(todo.Agent, name), byAgent
		}
		for _, rule := range lacking {
			among[rule] = true
		}
		if seen != nil {
			todo.Seen = append(todo.Seen, ImportHostSeen{Host: name, At: seen.SeenAt})
		}
	}
	todo.Assignments, todo.AgentAssignments = r.inFileOrder(assignments), r.inFileOrder(byAgent)
	return todo, nil
}

// lackedBy names the rules whose lines a host with the list seen lacks: all of
// them when no list is. needed keeps the lines of each assignment.
func (r *importRun) lackedBy(seen *resource.HostAllowList, rules []importedRule, needed map[string][]string) ([]string, error) {
	var lacking []string
	for _, rule := range rules {
		lines, ok := needed[rule.name]
		if !ok {
			var err error
			if lines, err = r.neededLines(rule.spec); err != nil {
				return nil, err
			}
			needed[rule.name] = lines
		}
		if seen == nil || seen.Lacks(lines) {
			lacking = append(lacking, rule.name)
		}
	}
	return lacking, nil
}

// inFileOrder gives the names of the file's assignments that are in set, each
// once.
func (r *importRun) inFileOrder(set map[string]bool) []string {
	var names []string
	for _, rule := range r.rules {
		if set[rule.name] && !slices.Contains(names, rule.name) {
			names = append(names, rule.name)
		}
	}
	return names
}

// seenList is the last allow list seen on host as it is now; nil when none was,
// or when the root service was found missing or refusing since.
func (r *importRun) seenList(host *resource.Host) (*resource.HostAllowList, error) {
	list, err := r.allowLists.GetHostAllowList(r.ctx, r.principal.WorkspaceID, host.Metadata.ID)
	if errors.Is(err, resource.ErrHostAllowListNotFound) {
		return nil, nil
	}
	if err != nil || list.HostGeneration != host.Metadata.Generation {
		return nil, err
	}
	found, err := r.executors.GetHostRootExecutor(r.ctx, r.principal.WorkspaceID, host.Metadata.ID)
	if errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		return list, nil
	}
	if err != nil {
		return nil, err
	}
	if found.State != resource.RootExecutorPresent && found.CheckedAt.After(list.SeenAt) {
		return nil, nil
	}
	return list, nil
}

// neededLines are those that a host of an assignment with spec must allow.
func (r *importRun) neededLines(spec resource.ConfigAssignmentSpec) ([]string, error) {
	parsed, err := r.reader.parsedRevision(r.ctx, r.principal.WorkspaceID, &resource.ConfigAssignment{ConfigAssignmentSpec: spec})
	if err != nil {
		return nil, err
	}
	list, err := parsed.AllowList()
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	return list.Lines, nil
}

// hasAgent says that host is reached by the agent, which hosts prepare does not
// change.
func (r *importRun) hasAgent(host *resource.Host) (bool, error) {
	revision, err := r.accessRevision(host)
	return revision != nil && revision.Spec.Connector == resource.ConnectorAgent, err
}

// accessRevision is the current access entry of host; nil when it has none of
// those the import knows.
func (r *importRun) accessRevision(host *resource.Host) (*resource.AccessProfileRevision, error) {
	index := slices.IndexFunc(r.profiles, func(profile resource.AccessProfile) bool { return profile.ID == host.Spec.AccessProfileID })
	if index < 0 {
		return nil, nil
	}
	profile := r.profiles[index]
	return r.host.profiles.GetAccessProfileRevision(r.ctx, r.principal.WorkspaceID, profile.ID, profile.CurrentRevision)
}
