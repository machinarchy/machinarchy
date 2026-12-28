package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// ConfigRolloutSettings are counts of hosts; a zero FailureThreshold is the
// server's default of 1, a zero CanarySize no canary, a nil HealthGate no gate.
type ConfigRolloutSettings struct {
	BatchSize        int `json:"batchSize"`
	FailureThreshold int `json:"failureThreshold,omitempty"`
	CanarySize       int `json:"canarySize,omitempty"`

	HealthGate *RolloutHealthGate `json:"healthGate,omitempty"`
}

// RolloutHealthGate checks each batch but the last; a nil delay is the
// server's default of 60 seconds.
type RolloutHealthGate struct {
	DelaySeconds *int `json:"delaySeconds,omitempty" yaml:"delaySeconds,omitempty"`
}

// RolloutGate is the health gate after one batch.
type RolloutGate struct {
	State        string               `json:"state" yaml:"state"`
	CheckAt      time.Time            `json:"checkAt" yaml:"checkAt"`
	DueAt        *time.Time           `json:"dueAt,omitempty" yaml:"dueAt,omitempty"`
	OperationIDs []string             `json:"operationIds,omitempty" yaml:"operationIds,omitempty"`
	FailedHosts  []RolloutGateFailure `json:"failedHosts,omitempty" yaml:"failedHosts,omitempty"`
}

type RolloutGateFailure struct {
	HostID     string `json:"hostId" yaml:"hostId"`
	ErrorClass string `json:"errorClass" yaml:"errorClass"`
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
	HealthGate       *RolloutHealthGate   `json:"healthGate,omitempty" yaml:"healthGate,omitempty"`
	ReleasedBatch    int                  `json:"releasedBatch" yaml:"releasedBatch"`
	Failures         int                  `json:"failures" yaml:"failures"`
	TotalFailures    int                  `json:"totalFailures" yaml:"totalFailures"`
	Actor            PlanActor            `json:"actor" yaml:"actor"`
	Approval         *RolloutApproval     `json:"approval,omitempty" yaml:"approval,omitempty"`
	TwoStages        bool                 `json:"twoStages,omitempty" yaml:"twoStages,omitempty"`
	SecondApproval   *RolloutApproval     `json:"secondApproval,omitempty" yaml:"secondApproval,omitempty"`
	CreatedAt        time.Time            `json:"createdAt" yaml:"createdAt"`
	UpdatedAt        time.Time            `json:"updatedAt" yaml:"updatedAt"`
	ExpiresAt        time.Time            `json:"expiresAt" yaml:"expiresAt"`
	Batches          []ConfigRolloutBatch `json:"batches" yaml:"batches"`
	Hosts            []ConfigRolloutHost  `json:"hosts" yaml:"hosts"`
}

// ConfigRolloutSummary is a rollout in a list, without its batches and Hosts.
type ConfigRolloutSummary struct {
	ID             string           `json:"id" yaml:"id"`
	AssignmentID   string           `json:"assignmentId" yaml:"assignmentId"`
	PlanID         string           `json:"planId" yaml:"planId"`
	State          string           `json:"state" yaml:"state"`
	Reason         string           `json:"reason,omitempty" yaml:"reason,omitempty"`
	Hosts          int              `json:"hosts" yaml:"hosts"`
	ReleasedBatch  int              `json:"releasedBatch" yaml:"releasedBatch"`
	TotalFailures  int              `json:"totalFailures" yaml:"totalFailures"`
	CanarySize     int              `json:"canarySize,omitempty" yaml:"canarySize,omitempty"`
	Actor          PlanActor        `json:"actor" yaml:"actor"`
	Approval       *RolloutApproval `json:"approval,omitempty" yaml:"approval,omitempty"`
	TwoStages      bool             `json:"twoStages,omitempty" yaml:"twoStages,omitempty"`
	SecondApproval *RolloutApproval `json:"secondApproval,omitempty" yaml:"secondApproval,omitempty"`
	CreatedAt      time.Time        `json:"createdAt" yaml:"createdAt"`
	UpdatedAt      time.Time        `json:"updatedAt" yaml:"updatedAt"`
	ExpiresAt      time.Time        `json:"expiresAt" yaml:"expiresAt"`
}

type RolloutApproval struct {
	ExpiresAt       time.Time  `json:"expiresAt" yaml:"expiresAt"`
	Decision        string     `json:"decision,omitempty" yaml:"decision,omitempty"`
	DecidedByUserID int        `json:"decidedByUserId,omitempty" yaml:"decidedByUserId,omitempty"`
	DecidedAt       *time.Time `json:"decidedAt,omitempty" yaml:"decidedAt,omitempty"`
	// Note says of a decision "confirmed" why the only owner could make it.
	Note string `json:"note,omitempty" yaml:"note,omitempty"`
}

type ConfigRolloutBatch struct {
	Number    int    `json:"number" yaml:"number"`
	State     string `json:"state" yaml:"state"`
	Hosts     int    `json:"hosts" yaml:"hosts"`
	Succeeded int    `json:"succeeded" yaml:"succeeded"`
	Failed    int    `json:"failed" yaml:"failed"`

	Gate *RolloutGate `json:"gate,omitempty" yaml:"gate,omitempty"`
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

func (c *HTTPClient) ListConfigRollouts(ctx context.Context, state, cursor string) (Page[ConfigRolloutSummary], error) {
	query := url.Values{}
	if state != "" {
		query.Set("state", state)
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	path := managedPath("config-rollouts")
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var page Page[ConfigRolloutSummary]
	err := c.get(ctx, path, &page)
	return page, err
}

func (c *HTTPClient) GetConfigRollout(ctx context.Context, id string) (*ConfigRollout, error) {
	var rollout ConfigRollout
	if err := c.get(ctx, managedPath("config-rollouts", id), &rollout); err != nil {
		return nil, err
	}
	return &rollout, nil
}

// ChangeConfigRollout does one of pause, resume, abort, approve or reject.
// Resume takes the environments confirmed in this invocation with it. stage is
// the approval stage of an approve or reject; 0 sends none, which the server
// reads as the first.
func (c *HTTPClient) ChangeConfigRollout(ctx context.Context, id, action string, stage int) (*ConfigRollout, error) {
	var body any
	switch {
	case action == "resume":
		body = struct {
			ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
		}{c.confirmedEnvs()}
	case stage != 0:
		body = struct {
			Stage int `json:"stage"`
		}{stage}
	}
	var rollout ConfigRollout
	if err := c.request(ctx, http.MethodPost, managedPath("config-rollouts", id, action), body, &rollout); err != nil {
		return nil, err
	}
	return &rollout, nil
}
