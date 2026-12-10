package api

import (
	"context"
	"net/http"
	"time"
)

// ConfigApply is the latest apply of a plan (ADR-078). For a caller without
// runs:execute the server leaves out changes and messages.
type ConfigApply struct {
	PlanID string `json:"planId" yaml:"planId"`
	// RolloutID is set when the apply is released in batches.
	RolloutID    string            `json:"rolloutId,omitempty" yaml:"rolloutId,omitempty"`
	AssignmentID string            `json:"assignmentId" yaml:"assignmentId"`
	Revision     uint64            `json:"revision" yaml:"revision"`
	CreatedAt    time.Time         `json:"createdAt" yaml:"createdAt"`
	CreatedBy    PlanActor         `json:"createdBy" yaml:"createdBy"`
	State        string            `json:"state" yaml:"state"`
	Hosts        []ConfigApplyHost `json:"hosts" yaml:"hosts"`
}

type ConfigApplyHost struct {
	HostID      string            `json:"hostId" yaml:"hostId"`
	Name        string            `json:"name" yaml:"name"`
	OperationID string            `json:"operationId" yaml:"operationId"`
	State       string            `json:"state" yaml:"state"`
	ErrorClass  string            `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	Items       []ConfigApplyItem `json:"items" yaml:"items"`
}

type ConfigApplyItem struct {
	ID                 string             `json:"id" yaml:"id"`
	Type               string             `json:"type" yaml:"type"`
	Status             string             `json:"status" yaml:"status"`
	Error              *ConfigItemError   `json:"error,omitempty" yaml:"error,omitempty"`
	BlockedBy          []string           `json:"blockedBy,omitempty" yaml:"blockedBy,omitempty"`
	Changes            []ConfigItemChange `json:"changes,omitempty" yaml:"changes,omitempty"`
	HostMayHaveChanged bool               `json:"hostMayHaveChanged" yaml:"hostMayHaveChanged"`
	Truncated          bool               `json:"truncated,omitempty" yaml:"truncated,omitempty"`
}

// ApplyConfigPlan applies the plan with this hash. The environments confirmed
// in this invocation go with it, for the server to check.
func (c *HTTPClient) ApplyConfigPlan(ctx context.Context, plan, hash string) (*ConfigApply, error) {
	body := struct {
		Hash               string   `json:"hash"`
		ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	}{hash, c.confirmedEnvs()}
	var apply ConfigApply
	if err := c.request(ctx, http.MethodPost, managedPath("config-plans", plan, "apply"), body, &apply); err != nil {
		return nil, err
	}
	return &apply, nil
}

func (c *HTTPClient) GetConfigApply(ctx context.Context, plan string) (*ConfigApply, error) {
	var apply ConfigApply
	if err := c.get(ctx, managedPath("config-plans", plan, "apply"), &apply); err != nil {
		return nil, err
	}
	return &apply, nil
}
