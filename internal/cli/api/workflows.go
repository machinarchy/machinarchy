package api

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// WorkflowClient is the workflow surface of the managed API (ADR-088). A server
// that predates workflows answers with 404.
type WorkflowClient interface {
	ListWorkflows(ctx context.Context, cursor string) (Page[Workflow], error)
	// GetWorkflow finds a workflow by ID or name.
	GetWorkflow(ctx context.Context, ref string) (*Workflow, error)
	CreateWorkflow(ctx context.Context, name, document string) (*Workflow, error)
	// PublishWorkflowVersion adds the version after latest, the highest the
	// caller saw.
	PublishWorkflowVersion(ctx context.Context, id string, latest uint64, document string) (*WorkflowVersion, error)
	ListWorkflowVersions(ctx context.Context, ref, cursor string) (Page[WorkflowVersion], error)
	GetWorkflowVersion(ctx context.Context, ref string, number uint64) (*WorkflowVersion, error)

	// StartWorkflowRun sends the environments confirmed in this invocation with
	// the settings.
	StartWorkflowRun(ctx context.Context, ref string, settings WorkflowRunSettings) (*WorkflowRun, error)
	ListWorkflowRuns(ctx context.Context, ref, cursor string) (Page[WorkflowRunSummary], error)
	GetWorkflowRun(ctx context.Context, id string) (*WorkflowRun, error)
	// ChangeWorkflowRun does one of pause, resume, abort, approve or reject.
	// step is the approval step of a decision, "" for the approval before the
	// first step.
	ChangeWorkflowRun(ctx context.Context, id, action, step string) (*WorkflowRun, error)
}

var _ WorkflowClient = (*HTTPClient)(nil)

// Workflow is a named list of immutable versions.
type Workflow struct {
	ID            string    `json:"id" yaml:"id"`
	Name          string    `json:"name" yaml:"name"`
	LatestVersion uint64    `json:"latestVersion" yaml:"latestVersion"`
	CreatedAt     time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy     int       `json:"createdBy" yaml:"createdBy"`
}

// WorkflowVersion is one version; lists leave Document out.
type WorkflowVersion struct {
	WorkflowID string    `json:"workflowId" yaml:"workflowId"`
	Number     uint64    `json:"number" yaml:"number"`
	Document   any       `json:"document,omitempty" yaml:"document,omitempty"`
	SHA256     string    `json:"sha256,omitempty" yaml:"sha256,omitempty"`
	CreatedAt  time.Time `json:"createdAt" yaml:"createdAt"`
	CreatedBy  int       `json:"createdBy" yaml:"createdBy"`
}

// WorkflowPlanReference names a reviewed plan.
type WorkflowPlanReference struct {
	PlanID string `json:"planId" yaml:"planId"`
	Hash   string `json:"hash" yaml:"hash"`
}

// WorkflowRunSettings say which version runs on which hosts, and how. A zero
// Version is the latest, a zero FailureThreshold the server's default of 1.
type WorkflowRunSettings struct {
	Version          uint64                  `json:"version,omitempty"`
	HostIDs          []string                `json:"hostIds"`
	BatchSize        int                     `json:"batchSize"`
	FailureThreshold int                     `json:"failureThreshold,omitempty"`
	Plans            []WorkflowPlanReference `json:"plans,omitempty"`
	// IdempotencyKey is sent as a header (ADR-072 §4); empty sends none.
	IdempotencyKey string `json:"-"`
}

// WorkflowRun is a run with its stages, steps and hosts.
type WorkflowRun struct {
	ID           string `json:"id" yaml:"id"`
	WorkflowID   string `json:"workflowId" yaml:"workflowId"`
	WorkflowName string `json:"workflowName" yaml:"workflowName"`
	Version      uint64 `json:"workflowVersion" yaml:"workflowVersion"`
	State        string `json:"state" yaml:"state"`
	// IdempotencyKey echoes the key the run was started with.
	IdempotencyKey   string    `json:"idempotencyKey,omitempty" yaml:"idempotencyKey,omitempty"`
	Reason           string    `json:"reason,omitempty" yaml:"reason,omitempty"`
	BatchSize        int       `json:"batchSize" yaml:"batchSize"`
	FailureThreshold int       `json:"failureThreshold" yaml:"failureThreshold"`
	Batch            int       `json:"batch" yaml:"batch"`
	Failures         int       `json:"failures" yaml:"failures"`
	TotalFailures    int       `json:"totalFailures" yaml:"totalFailures"`
	Actor            PlanActor `json:"actor" yaml:"actor"`
	CreatedByUserID  int       `json:"createdByUserId" yaml:"createdByUserId"`
	CreatedAt        time.Time `json:"createdAt" yaml:"createdAt"`
	UpdatedAt        time.Time `json:"updatedAt" yaml:"updatedAt"`
	ExpiresAt        time.Time `json:"expiresAt" yaml:"expiresAt"`
	WaitingStep      *string   `json:"waitingStep,omitempty" yaml:"waitingStep,omitempty"`
	// Approval is the one before the first step.
	Approval      *RolloutApproval       `json:"approval,omitempty" yaml:"approval,omitempty"`
	StepApprovals []WorkflowStepApproval `json:"stepApprovals,omitempty" yaml:"stepApprovals,omitempty"`
	Plans         []WorkflowPlan         `json:"plans,omitempty" yaml:"plans,omitempty"`
	Batches       []WorkflowBatch        `json:"batches" yaml:"batches"`
	Hosts         []WorkflowHost         `json:"hosts" yaml:"hosts"`
	Stages        []WorkflowStage        `json:"stages" yaml:"stages"`
}

type WorkflowStepApproval struct {
	StepID   string          `json:"stepId" yaml:"stepId"`
	Approval RolloutApproval `json:"approval" yaml:"approval"`
}

type WorkflowPlan struct {
	StepID       string `json:"stepId" yaml:"stepId"`
	AssignmentID string `json:"assignmentId" yaml:"assignmentId"`
	PlanID       string `json:"planId" yaml:"planId"`
	Hash         string `json:"hash" yaml:"hash"`
}

type WorkflowBatch struct {
	Number    int    `json:"number" yaml:"number"`
	State     string `json:"state" yaml:"state"`
	Hosts     int    `json:"hosts" yaml:"hosts"`
	Succeeded int    `json:"succeeded" yaml:"succeeded"`
	Failed    int    `json:"failed" yaml:"failed"`
}

type WorkflowHost struct {
	HostID     string `json:"hostId" yaml:"hostId"`
	Name       string `json:"name" yaml:"name"`
	Batch      int    `json:"batch" yaml:"batch"`
	State      string `json:"state" yaml:"state"`
	ErrorClass string `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
}

type WorkflowStage struct {
	Number    int            `json:"number" yaml:"number"`
	Parallel  bool           `json:"parallel,omitempty" yaml:"parallel,omitempty"`
	Running   int            `json:"running" yaml:"running"`
	Succeeded int            `json:"succeeded" yaml:"succeeded"`
	Failed    int            `json:"failed" yaml:"failed"`
	Skipped   int            `json:"skipped" yaml:"skipped"`
	Steps     []WorkflowStep `json:"steps" yaml:"steps"`
}

// WorkflowStep is a step with what happened on each host that took it.
type WorkflowStep struct {
	ID           string           `json:"id" yaml:"id"`
	Kind         string           `json:"kind" yaml:"kind"`
	Hosts        []WorkflowResult `json:"hosts,omitempty" yaml:"hosts,omitempty"`
	Compensation []WorkflowStep   `json:"compensation,omitempty" yaml:"compensation,omitempty"`
}

type WorkflowResult struct {
	HostID      string     `json:"hostId" yaml:"hostId"`
	State       string     `json:"state" yaml:"state"`
	ErrorClass  string     `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	OperationID string     `json:"operationId,omitempty" yaml:"operationId,omitempty"`
	StartedAt   time.Time  `json:"startedAt" yaml:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt,omitempty" yaml:"finishedAt,omitempty"`
}

// WorkflowRunSummary is a run in the history of a workflow.
type WorkflowRunSummary struct {
	ID              string    `json:"id" yaml:"id"`
	Version         uint64    `json:"workflowVersion" yaml:"workflowVersion"`
	State           string    `json:"state" yaml:"state"`
	Reason          string    `json:"reason,omitempty" yaml:"reason,omitempty"`
	Hosts           int       `json:"hosts" yaml:"hosts"`
	TotalFailures   int       `json:"totalFailures" yaml:"totalFailures"`
	CreatedByUserID int       `json:"createdByUserId" yaml:"createdByUserId"`
	CreatedAt       time.Time `json:"createdAt" yaml:"createdAt"`
	UpdatedAt       time.Time `json:"updatedAt" yaml:"updatedAt"`
}

func cursorQuery(path, cursor string) string {
	values := url.Values{}
	if cursor != "" {
		values.Set("cursor", cursor)
	}
	return withQuery(path, values)
}

func (c *HTTPClient) ListWorkflows(ctx context.Context, cursor string) (Page[Workflow], error) {
	var page Page[Workflow]
	err := c.get(ctx, cursorQuery(managedPath("workflows"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetWorkflow(ctx context.Context, ref string) (*Workflow, error) {
	var workflow Workflow
	if err := c.get(ctx, managedPath("workflows", ref), &workflow); err != nil {
		return nil, err
	}
	return &workflow, nil
}

func (c *HTTPClient) CreateWorkflow(ctx context.Context, name, document string) (*Workflow, error) {
	body := struct {
		Name     string `json:"name"`
		Document string `json:"document"`
	}{name, document}
	var workflow Workflow
	if err := c.request(ctx, http.MethodPost, managedPath("workflows"), body, &workflow); err != nil {
		return nil, err
	}
	return &workflow, nil
}

func (c *HTTPClient) PublishWorkflowVersion(ctx context.Context, id string, latest uint64, document string) (*WorkflowVersion, error) {
	body := struct {
		ExpectedVersion uint64 `json:"expectedVersion"`
		Document        string `json:"document"`
	}{latest, document}
	var version WorkflowVersion
	if err := c.request(ctx, http.MethodPost, managedPath("workflows", id, "versions"), body, &version); err != nil {
		return nil, err
	}
	return &version, nil
}

func (c *HTTPClient) ListWorkflowVersions(ctx context.Context, ref, cursor string) (Page[WorkflowVersion], error) {
	var page Page[WorkflowVersion]
	err := c.get(ctx, cursorQuery(managedPath("workflows", ref, "versions"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetWorkflowVersion(ctx context.Context, ref string, number uint64) (*WorkflowVersion, error) {
	var version WorkflowVersion
	if err := c.get(ctx, managedPath("workflows", ref, "versions", strconv.FormatUint(number, 10)), &version); err != nil {
		return nil, err
	}
	return &version, nil
}

func (c *HTTPClient) StartWorkflowRun(ctx context.Context, ref string, settings WorkflowRunSettings) (*WorkflowRun, error) {
	body := struct {
		WorkflowRunSettings
		ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	}{settings, c.confirmedEnvs()}
	var run WorkflowRun
	if err := c.requestWithHeaders(ctx, http.MethodPost, managedPath("workflows", ref, "runs"), idempotencyHeader(settings.IdempotencyKey), body, &run); err != nil {
		return nil, err
	}
	return &run, nil
}

func (c *HTTPClient) ListWorkflowRuns(ctx context.Context, ref, cursor string) (Page[WorkflowRunSummary], error) {
	var page Page[WorkflowRunSummary]
	err := c.get(ctx, cursorQuery(managedPath("workflows", ref, "runs"), cursor), &page)
	return page, err
}

func (c *HTTPClient) GetWorkflowRun(ctx context.Context, id string) (*WorkflowRun, error) {
	var run WorkflowRun
	if err := c.get(ctx, managedPath("workflow-runs", id), &run); err != nil {
		return nil, err
	}
	return &run, nil
}

func (c *HTTPClient) ChangeWorkflowRun(ctx context.Context, id, action, step string) (*WorkflowRun, error) {
	var body any
	switch {
	case action == "resume":
		body = struct {
			ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
		}{c.confirmedEnvs()}
	case step != "":
		body = struct {
			StepID string `json:"stepId"`
		}{step}
	}
	var run WorkflowRun
	if err := c.request(ctx, http.MethodPost, managedPath("workflow-runs", id, action), body, &run); err != nil {
		return nil, err
	}
	return &run, nil
}
