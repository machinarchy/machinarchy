package api

import (
	"context"
	"encoding/json"
	"net/http"
)

// The tasks of hosts prepare: one looks at a host's list, one changes it.
const (
	TaskExecutorLook    = "executor.look"
	TaskExecutorPrepare = "executor.prepare"
)

// HostPreparationInput asks the server to prepare the hosts of a look.
type HostPreparationInput struct {
	LookID          string   `json:"lookId"`
	HostIDs         []string `json:"hostIds,omitempty"`
	AccessProfileID string   `json:"accessProfileId"`
	Assignments     []string `json:"assignments,omitempty"`
	Allow           []string `json:"allow,omitempty"`
	Drop            []string `json:"drop,omitempty"`
	DropUnused      bool     `json:"dropUnused,omitempty"`
	Remove          bool     `json:"remove,omitempty"`
	// ValidateOnly asks what would happen and stores nothing.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ConfirmEnvironment is set by the client, as in OperationInput.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// PrepareInput is what an executor.prepare run changes, host by host.
type PrepareInput struct {
	Profile string `json:"profile" yaml:"profile"`
	// Access is the entry with sudo; a run of an older server has none.
	Access      *PrepareAccess      `json:"access,omitempty" yaml:"access,omitempty"`
	Look        string              `json:"look" yaml:"look"`
	Assignments []PrepareAssignment `json:"assignments,omitempty" yaml:"assignments,omitempty"`
	Lists       []PrepareList       `json:"lists" yaml:"lists"`
	Remove      bool                `json:"remove,omitempty" yaml:"remove,omitempty"`
}

// PrepareAccess is the entry whose login has sudo.
type PrepareAccess struct {
	Name     string `json:"name" yaml:"name"`
	User     string `json:"user" yaml:"user"`
	Revision uint64 `json:"revision" yaml:"revision"`
}

type PrepareAssignment struct {
	ID       string `json:"id" yaml:"id"`
	Name     string `json:"name" yaml:"name"`
	Revision uint64 `json:"revision" yaml:"revision"`
}

// PrepareList is one change of an allow list, for every host that has that list.
type PrepareList struct {
	Hosts []string `json:"hosts" yaml:"hosts"`
	// Login joins or leaves the group that may use the root service.
	Login     PrepareLogin `json:"login" yaml:"login"`
	Service   bool         `json:"service" yaml:"service"`
	Before    string       `json:"before" yaml:"before"`
	BeforeSum string       `json:"beforeSha256" yaml:"beforeSha256"`
	Keep      []AllowLine  `json:"keep" yaml:"keep"`
	Add       []AllowLine  `json:"add" yaml:"add"`
	Drop      []string     `json:"drop" yaml:"drop"`
	AfterSum  string       `json:"afterSha256" yaml:"afterSha256"`
}

// PrepareLogin is the hosts' own login, with the access entry it comes from.
type PrepareLogin struct {
	User     string `json:"user" yaml:"user"`
	Profile  string `json:"profile" yaml:"profile"`
	Revision uint64 `json:"revision" yaml:"revision"`
}

type AllowLine struct {
	Line string `json:"line" yaml:"line"`
	From string `json:"from" yaml:"from"`
	Root bool   `json:"root,omitempty" yaml:"root,omitempty"`
}

// HostPreparation is what the server would do, or the run that waits to do it.
type HostPreparation struct {
	PrepareInput           `yaml:",inline"`
	UsersWithUnknownGroups []string   `json:"usersWithUnknownGroups,omitempty" yaml:"usersWithUnknownGroups,omitempty"`
	Operation              *Operation `json:"operation,omitempty" yaml:"operation,omitempty"`
}

// PrepareInput reads what an executor.prepare run changes; ok is false for any
// other task and for a run of an older server.
func (t *TaskSpec) PrepareInput() (input PrepareInput, ok bool) {
	if t == nil || t.Name != TaskExecutorPrepare || json.Unmarshal(t.Input, &input) != nil {
		return PrepareInput{}, false
	}
	return input, len(input.Lists) > 0
}

// PrepareHosts works out a preparation, and stores it unless ValidateOnly is set.
func (c *HTTPClient) PrepareHosts(ctx context.Context, input HostPreparationInput) (*HostPreparation, error) {
	input.ConfirmEnvironment = c.confirmedEnvs()
	var out HostPreparation
	if err := c.request(ctx, http.MethodPost, managedPath("host-preparations"), input, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// HostPermissionInput asks for the lines that hosts with the agent need.
type HostPermissionInput struct {
	HostIDs     []string `json:"hostIds"`
	Assignments []string `json:"assignments"`
	Allow       []string `json:"allow,omitempty"`
	// ValidateOnly looks only: nothing is recorded in the audit trail.
	ValidateOnly bool `json:"validateOnly,omitempty"`
	// ConfirmEnvironment is set by the client, as in OperationInput.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
}

// HostPermissions are the allow list lines that root pastes on those hosts.
type HostPermissions struct {
	Assignments            []PrepareAssignment `json:"assignments" yaml:"assignments"`
	Hosts                  []HostPermission    `json:"hosts" yaml:"hosts"`
	UsersWithUnknownGroups []string            `json:"usersWithUnknownGroups,omitempty" yaml:"usersWithUnknownGroups,omitempty"`
}

type HostPermission struct {
	HostID string      `json:"hostId" yaml:"hostId"`
	Name   string      `json:"name" yaml:"name"`
	Lines  []AllowLine `json:"lines" yaml:"lines"`
}

// IssueHostPermissions returns the lines, which the server records first.
func (c *HTTPClient) IssueHostPermissions(ctx context.Context, input HostPermissionInput) (*HostPermissions, error) {
	input.ConfirmEnvironment = c.confirmedEnvs()
	var out HostPermissions
	if err := c.request(ctx, http.MethodPost, managedPath("host-permissions"), input, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
