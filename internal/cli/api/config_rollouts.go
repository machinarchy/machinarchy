package api

import (
	"context"
	"net/http"
	"time"
)

// ConfigRolloutSettings are counts of hosts; a zero FailureThreshold is the
// server's default of 1, a zero CanarySize no canary.
type ConfigRolloutSettings struct {
	BatchSize        int `json:"batchSize"`
	FailureThreshold int `json:"failureThreshold,omitempty"`
	CanarySize       int `json:"canarySize,omitempty"`
}

// ConfigRollout is an apply released in batches (ADR-085).
type ConfigRollout struct {
	ID               string               `json:"id" yaml:"id"`
	AssignmentID     string               `json:"assignmentId" yaml:"assignmentId"`
	PlanID           string               `json:"planId" yaml:"planId"`
	State            string               `json:"state" yaml:"state"`
	Reason           string               `json:"reason,omitempty" yaml:"reason,omitempty"`
	BatchSize        int                  `json:"batchSize" yaml:"batchSize"`
	FailureThreshold int                  `json:"failureThreshold" yaml:"failureThreshold"`
	CanarySize       int                  `json:"canarySize,omitempty" yaml:"canarySize,omitempty"`
	ReleasedBatch    int                  `json:"releasedBatch" yaml:"releasedBatch"`
	Failures         int                  `json:"failures" yaml:"failures"`
	TotalFailures    int                  `json:"totalFailures" yaml:"totalFailures"`
	Actor            PlanActor            `json:"actor" yaml:"actor"`
	Approval         *RolloutApproval     `json:"approval,omitempty" yaml:"approval,omitempty"`
	CreatedAt        time.Time            `json:"createdAt" yaml:"createdAt"`
	UpdatedAt        time.Time            `json:"updatedAt" yaml:"updatedAt"`
	ExpiresAt        time.Time            `json:"expiresAt" yaml:"expiresAt"`
	Batches          []ConfigRolloutBatch `json:"batches" yaml:"batches"`
	Hosts            []ConfigRolloutHost  `json:"hosts" yaml:"hosts"`
}

type RolloutApproval struct {
	ExpiresAt       time.Time  `json:"expiresAt" yaml:"expiresAt"`
	Decision        string     `json:"decision,omitempty" yaml:"decision,omitempty"`
	DecidedByUserID int        `json:"decidedByUserId,omitempty" yaml:"decidedByUserId,omitempty"`
	DecidedAt       *time.Time `json:"decidedAt,omitempty" yaml:"decidedAt,omitempty"`
}

type ConfigRolloutBatch struct {
	Number    int    `json:"number" yaml:"number"`
	State     string `json:"state" yaml:"state"`
	Hosts     int    `json:"hosts" yaml:"hosts"`
	Succeeded int    `json:"succeeded" yaml:"succeeded"`
	Failed    int    `json:"failed" yaml:"failed"`
}

type ConfigRolloutHost struct {
	HostID      string `json:"hostId" yaml:"hostId"`
	Name        string `json:"name" yaml:"name"`
	Batch       int    `json:"batch" yaml:"batch"`
	State       string `json:"state" yaml:"state"`
	ErrorClass  string `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	OperationID string `json:"operationId,omitempty" yaml:"operationId,omitempty"`
}

// StartConfigRollout applies the plan with this hash in batches. A server that
// predates rollouts refuses the unknown field and applies nothing.
func (c *HTTPClient) StartConfigRollout(ctx context.Context, plan, hash string, settings ConfigRolloutSettings) (*ConfigApply, error) {
	body := struct {
		Hash               string                `json:"hash"`
		ConfirmEnvironment []string              `json:"confirmEnvironment,omitempty"`
		Rollout            ConfigRolloutSettings `json:"rollout"`
	}{hash, c.confirmedEnvs(), settings}
	var apply ConfigApply
	if err := c.request(ctx, http.MethodPost, managedPath("config-plans", plan, "apply"), body, &apply); err != nil {
		return nil, err
	}
	return &apply, nil
}

func (c *HTTPClient) GetConfigRollout(ctx context.Context, id string) (*ConfigRollout, error) {
	var rollout ConfigRollout
	if err := c.get(ctx, managedPath("config-rollouts", id), &rollout); err != nil {
		return nil, err
	}
	return &rollout, nil
}

// ChangeConfigRollout does one of pause, resume, abort, approve or reject.
// Resume takes the environments confirmed in this invocation with it.
func (c *HTTPClient) ChangeConfigRollout(ctx context.Context, id, action string) (*ConfigRollout, error) {
	var body any
	if action == "resume" {
		body = struct {
			ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
		}{c.confirmedEnvs()}
	}
	var rollout ConfigRollout
	if err := c.request(ctx, http.MethodPost, managedPath("config-rollouts", id, action), body, &rollout); err != nil {
		return nil, err
	}
	return &rollout, nil
}
