package api

import (
	"context"
	"time"
)

// Provenance traces what a plan changed back to its revision and the people
// behind it.
type Provenance struct {
	AssignmentID string `json:"assignmentId" yaml:"assignmentId"`
	// Revision has a zero CreatedBy when the server did not record who
	// published it.
	Revision ExplainRevision `json:"revision" yaml:"revision"`
	Plan     ProvenancePlan  `json:"plan" yaml:"plan"`
	// Applies are every apply of the plan, newest first.
	Applies       []ProvenanceApply `json:"applies" yaml:"applies"`
	AuditIncluded bool              `json:"auditIncluded" yaml:"auditIncluded"`
	Events        []AuditEvent      `json:"events,omitempty" yaml:"events,omitempty"`
	Truncated     bool              `json:"truncated,omitempty" yaml:"truncated,omitempty"`
}

// ProvenancePlan is the traced plan and who requested it.
type ProvenancePlan struct {
	ID        string    `json:"id" yaml:"id"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy PlanActor `json:"createdBy" yaml:"createdBy"`
}

// ProvenanceApply is one apply of a plan: one request, one rollout or one
// workflow run.
type ProvenanceApply struct {
	CreatedAt     time.Time             `json:"createdAt" yaml:"createdAt"`
	CreatedBy     PlanActor             `json:"createdBy" yaml:"createdBy"`
	RolloutID     string                `json:"rolloutId,omitempty" yaml:"rolloutId,omitempty"`
	WorkflowRunID string                `json:"workflowRunId,omitempty" yaml:"workflowRunId,omitempty"`
	Operations    []ProvenanceOperation `json:"operations" yaml:"operations"`
}

// ProvenanceOperation is one run of an apply.
type ProvenanceOperation struct {
	ID        string             `json:"id" yaml:"id"`
	CreatedAt time.Time          `json:"createdAt" yaml:"createdAt"`
	CreatedBy PlanActor          `json:"createdBy" yaml:"createdBy"`
	State     string             `json:"state" yaml:"state"`
	Approval  *OperationApproval `json:"approval,omitempty" yaml:"approval,omitempty"`
	Hosts     []ProvenanceHost   `json:"hosts" yaml:"hosts"`
}

// ProvenanceHost is one Host a run targets.
type ProvenanceHost struct {
	HostID string `json:"hostId" yaml:"hostId"`
	Name   string `json:"name" yaml:"name"`
	State  string `json:"state" yaml:"state"`
}

// ConfigPlanProvenance traces a plan and every apply of it.
func (c *HTTPClient) ConfigPlanProvenance(ctx context.Context, plan string) (*Provenance, error) {
	return c.provenance(ctx, managedPath("config-plans", plan, "provenance"))
}

// RunProvenance traces the plan a run applied.
func (c *HTTPClient) RunProvenance(ctx context.Context, run string) (*Provenance, error) {
	return c.provenance(ctx, managedPath("operations", run, "provenance"))
}

func (c *HTTPClient) provenance(ctx context.Context, path string) (*Provenance, error) {
	var provenance Provenance
	if err := c.get(ctx, path, &provenance); err != nil {
		return nil, err
	}
	return &provenance, nil
}
