package resource

import (
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// ConfigAllowList is what the root executor of a Host must allow before a
// configuration can be checked and applied there.
type ConfigAllowList struct {
	// Lines go into /etc/machinarchy/executor/allow as they are. Those for
	// checking come first, then those for changing.
	Lines []string `json:"lines"`
	// UsersWithUnknownGroups are the accounts an item may take out of groups
	// that only the Host knows. Each such group needs a line of its own:
	// config.apply group NAME.
	UsersWithUnknownGroups []string `json:"usersWithUnknownGroups,omitempty"`
}

// AllowList returns the narrowest list for p: one line per task and target.
func (p *ParsedConfiguration) AllowList() (ConfigAllowList, error) {
	var list ConfigAllowList
	var observe, apply, grants []string
	for _, item := range p.Document.Items {
		_, key, err := configv1.TargetKey(item)
		if err != nil {
			return ConfigAllowList{}, err
		}
		observe = append(observe, agentv1.TaskConfigObserve+" "+item.Type+" "+key)
		apply = append(apply, agentv1.TaskConfigApply+" "+item.Type+" "+key)
		if item.Type != configv1.TypeUser {
			continue
		}
		user, err := configv1.ParseUserSpec(item.Spec)
		if err != nil {
			return ConfigAllowList{}, err
		}
		var groups []string
		if user.Group != nil {
			groups = append(groups, *user.Group)
		}
		if user.Groups != nil {
			groups = append(groups, *user.Groups...)
		}
		for _, group := range groups {
			grants = append(grants, agentv1.TaskConfigApply+" "+configv1.TypeGroup+" "+group)
		}
		absent := user.State != nil && *user.State == configv1.StateAbsent
		if absent || user.Group != nil || user.Groups != nil {
			list.UsersWithUnknownGroups = append(list.UsersWithUnknownGroups, user.Name)
		}
	}
	for _, line := range slices.Concat(observe, apply, grants) {
		if !slices.Contains(list.Lines, line) {
			list.Lines = append(list.Lines, line)
		}
	}
	return list, nil
}
