package api

import (
	"context"
	"net/http"
	"net/url"
	"time"
)

// ConfigPlan is what one plan of an assignment observed (ADR-078). For a caller
// without runs:execute the server leaves out Hash, changes, messages and
// fingerprints.
type ConfigPlan struct {
	ID                string           `json:"id" yaml:"id"`
	AssignmentID      string           `json:"assignmentId" yaml:"assignmentId"`
	AssignmentVersion uint64           `json:"assignmentVersion" yaml:"assignmentVersion"`
	ConfigurationID   string           `json:"configurationId" yaml:"configurationId"`
	Revision          uint64           `json:"revision" yaml:"revision"`
	DocumentSHA256    string           `json:"documentSha256" yaml:"documentSha256"`
	CreatedAt         time.Time        `json:"createdAt" yaml:"createdAt"`
	CreatedBy         PlanActor        `json:"createdBy" yaml:"createdBy"`
	State             string           `json:"state" yaml:"state"`
	Hash              string           `json:"hash,omitempty" yaml:"hash,omitempty"`
	Hosts             []ConfigPlanHost `json:"hosts" yaml:"hosts"`
	// ConfigPolicies is nil from a server that does not evaluate them.
	ConfigPolicies *ConfigPlanPolicies `json:"configPolicies,omitempty" yaml:"configPolicies,omitempty"`
	// Impact is nil from a server that keeps no host relationships.
	Impact *ConfigPlanImpact `json:"impact,omitempty" yaml:"impact,omitempty"`
}

// ConfigPlanSummary is a plan in a list: counts, no Hosts, items or changes.
type ConfigPlanSummary struct {
	ID                string    `json:"id" yaml:"id"`
	AssignmentID      string    `json:"assignmentId" yaml:"assignmentId"`
	AssignmentVersion uint64    `json:"assignmentVersion" yaml:"assignmentVersion"`
	ConfigurationID   string    `json:"configurationId" yaml:"configurationId"`
	Revision          uint64    `json:"revision" yaml:"revision"`
	DocumentSHA256    string    `json:"documentSha256" yaml:"documentSha256"`
	CreatedAt         time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy         PlanActor `json:"createdBy" yaml:"createdBy"`
	Items             int       `json:"items" yaml:"items"`
	Hosts             int       `json:"hosts" yaml:"hosts"`
	Applied           bool      `json:"applied" yaml:"applied"`
}

// ConfigPlanImpact lists the declared host relationships that lead to a host the
// plan may change. It blocks nothing (ADR-091).
type ConfigPlanImpact struct {
	Relationships []ConfigPlanImpactEntry `json:"relationships" yaml:"relationships"`
	Truncated     bool                    `json:"truncated" yaml:"truncated"`
}

// ConfigPlanImpactEntry says that From depends on To. Distance is 1 when To is a
// host of the plan.
type ConfigPlanImpactEntry struct {
	ID       string              `json:"id" yaml:"id"`
	From     ConfigPlanImpactEnd `json:"from" yaml:"from"`
	To       ConfigPlanImpactEnd `json:"to" yaml:"to"`
	Distance int                 `json:"distance" yaml:"distance"`
}

type ConfigPlanImpactEnd struct {
	HostID  string `json:"hostId" yaml:"hostId"`
	Name    string `json:"name" yaml:"name"`
	Service string `json:"service,omitempty" yaml:"service,omitempty"`
}

// ConfigPlanPolicies is what the config policies said about a plan. It blocks
// nothing (ADR-089).
type ConfigPlanPolicies struct {
	Evaluated       bool                     `json:"evaluated" yaml:"evaluated"`
	Policies        []ConfigPolicyEvaluation `json:"policies" yaml:"policies"`
	Violations      []ConfigPolicyViolation  `json:"violations" yaml:"violations"`
	TotalViolations int                      `json:"totalViolations" yaml:"totalViolations"`
}

type ConfigPolicyEvaluation struct {
	PolicyID     string `json:"policyId" yaml:"policyId"`
	Name         string `json:"name" yaml:"name"`
	Revision     uint64 `json:"revision" yaml:"revision"`
	NotEvaluated bool   `json:"notEvaluated,omitempty" yaml:"notEvaluated,omitempty"`
}

type ConfigPolicyViolation struct {
	PolicyID string `json:"policyId" yaml:"policyId"`
	Name     string `json:"name" yaml:"name"`
	Revision uint64 `json:"revision" yaml:"revision"`
	RuleID   string `json:"ruleId" yaml:"ruleId"`
	Check    string `json:"check" yaml:"check"`
	ItemID   string `json:"itemId,omitempty" yaml:"itemId,omitempty"`
}

// PlanActor is who requested a plan.
type PlanActor struct {
	UserID     int `json:"userId,omitempty" yaml:"userId,omitempty"`
	APITokenID int `json:"apiTokenId,omitempty" yaml:"apiTokenId,omitempty"`
}

type ConfigPlanHost struct {
	HostID      string `json:"hostId" yaml:"hostId"`
	Name        string `json:"name" yaml:"name"`
	OperationID string `json:"operationId,omitempty" yaml:"operationId,omitempty"`
	State       string `json:"state" yaml:"state"`
	ErrorClass  string `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	// Explanation says what ErrorClass means; nil from a server that does not say.
	Explanation *CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
	Items       []ConfigPlanItem `json:"items" yaml:"items"`
}

type ConfigPlanItem struct {
	ID          string               `json:"id" yaml:"id"`
	Type        string               `json:"type" yaml:"type"`
	Requires    []string             `json:"requires,omitempty" yaml:"requires,omitempty"`
	Dependents  []string             `json:"dependents,omitempty" yaml:"dependents,omitempty"`
	Status      string               `json:"status" yaml:"status"`
	Error       *ConfigItemError     `json:"error,omitempty" yaml:"error,omitempty"`
	Changes     []ConfigItemChange   `json:"changes,omitempty" yaml:"changes,omitempty"`
	Truncated   bool                 `json:"truncated,omitempty" yaml:"truncated,omitempty"`
	Conflicts   []ConfigPlanConflict `json:"conflicts,omitempty" yaml:"conflicts,omitempty"`
	Fingerprint string               `json:"fingerprint,omitempty" yaml:"fingerprint,omitempty"`
}

type ConfigItemError struct {
	Class   string `json:"class" yaml:"class"`
	Message string `json:"message,omitempty" yaml:"message,omitempty"`
}

type ConfigItemChange struct {
	Property string `json:"property" yaml:"property"`
	From     string `json:"from,omitempty" yaml:"from,omitempty"`
	To       string `json:"to,omitempty" yaml:"to,omitempty"`
}

// ConfigPlanConflict names another assignment that manages the same target.
type ConfigPlanConflict struct {
	ItemID         string `json:"itemId" yaml:"itemId"`
	AssignmentID   string `json:"assignmentId" yaml:"assignmentId"`
	AssignmentName string `json:"assignmentName" yaml:"assignmentName"`
	OtherItemID    string `json:"otherItemId" yaml:"otherItemId"`
}

// PlanConfigAssignment starts a plan; it changes no host.
func (c *HTTPClient) PlanConfigAssignment(ctx context.Context, assignment string) (*ConfigPlan, error) {
	var plan ConfigPlan
	if err := c.request(ctx, http.MethodPost, managedPath("config-assignments", assignment, "plans"), nil, &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (c *HTTPClient) GetConfigPlan(ctx context.Context, id string) (*ConfigPlan, error) {
	var plan ConfigPlan
	if err := c.get(ctx, managedPath("config-plans", id), &plan); err != nil {
		return nil, err
	}
	return &plan, nil
}

func (c *HTTPClient) ListConfigPlans(ctx context.Context, assignment, cursor string) (Page[ConfigPlanSummary], error) {
	query := url.Values{}
	if assignment != "" {
		query.Set("assignmentId", assignment)
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	path := managedPath("config-plans")
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	var page Page[ConfigPlanSummary]
	err := c.get(ctx, path, &page)
	return page, err
}
