package api

import "context"

// ConfigAllowList is what every host of an assignment must allow in
// /etc/machinarchy/executor/allow.
type ConfigAllowList struct {
	AssignmentID string                `json:"assignmentId" yaml:"assignmentId"`
	Name         string                `json:"name" yaml:"name"`
	Revision     uint64                `json:"revision" yaml:"revision"`
	Hosts        []ConfigAllowListHost `json:"hosts" yaml:"hosts"`
	Lines        []string              `json:"lines" yaml:"lines"`
	// UsersWithUnknownGroups are accounts that may lose groups only the host
	// knows. Each such group needs a line too.
	UsersWithUnknownGroups []string `json:"usersWithUnknownGroups,omitempty" yaml:"usersWithUnknownGroups,omitempty"`
}

type ConfigAllowListHost struct {
	HostID string `json:"hostId" yaml:"hostId"`
	Name   string `json:"name" yaml:"name"`
	// Agent says that the host has the agent, which hosts prepare does not
	// change. A server from before it says nothing.
	Agent bool `json:"agent,omitempty" yaml:"agent,omitempty"`
}

func (c *HTTPClient) GetConfigAllowList(ctx context.Context, assignment string) (*ConfigAllowList, error) {
	var list ConfigAllowList
	if err := c.get(ctx, managedPath("config-assignments", assignment, "allow-list"), &list); err != nil {
		return nil, err
	}
	return &list, nil
}
