package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// RetrySpec bounds the attempts on each host of an attached run.
type RetrySpec struct {
	MaxAttempts    int `json:"maxAttempts" yaml:"maxAttempts"`
	BackoffSeconds int `json:"backoffSeconds" yaml:"backoffSeconds"`
}

// OperationInput submits a task on a rule, bound to a previewed target set.
type OperationInput struct {
	Targets           TargetRule `json:"targets"`
	ExpectTargetsHash string     `json:"expectTargetsHash,omitempty"`
	// Template is sent in place of a task; Work then holds no task.
	Template *TemplateRun `json:"template,omitempty"`
	Work
	// RetryOf is the run this one retries. A server that predates it refuses
	// the unknown field and creates nothing.
	RetryOf string `json:"retryOf,omitempty"`
	// Reason says why. A server that predates it refuses the unknown field or
	// ignores it.
	Reason string `json:"reason,omitempty"`
	// SkipUnsupported asks to leave out the hosts the preview named apart.
	SkipUnsupported bool `json:"skipUnsupported,omitempty"`
	// AskApproval holds the run for another owner though no rule asks. A server
	// that predates it refuses the unknown field and creates nothing.
	AskApproval bool `json:"askApproval,omitempty"`
	// ConfirmEnvironment lists the protected environments the user confirmed
	// (set by the client); the server refuses a run that misses one.
	ConfirmEnvironment []string `json:"confirmEnvironment,omitempty"`
	// IdempotencyKey is sent as a header (ADR-072); empty sends none.
	IdempotencyKey string `json:"-"`
}

type Operation struct {
	ID        string    `json:"id" yaml:"id"`
	CreatedAt time.Time `json:"createdAt" yaml:"createdAt"`
	// CreatedBy is who started it; nil from a server that does not say.
	CreatedBy *OperationActor `json:"createdBy,omitempty" yaml:"createdBy,omitempty"`
	Spec      OperationSpec   `json:"spec" yaml:"spec"`
	Status    OperationStatus `json:"status" yaml:"status"`
	// Requested says that whoever started it may not run it alone and asked an
	// owner (ADR-139).
	Requested bool `json:"requested,omitempty" yaml:"requested,omitempty"`
	// IdempotencyKey echoes the key the Operation was submitted with.
	IdempotencyKey string `json:"idempotencyKey,omitempty" yaml:"idempotencyKey,omitempty"`
}

type OperationSpec struct {
	Work `yaml:",inline"`
	// Template is set when a run template built the run.
	Template *RunTemplateRef `json:"template,omitempty" yaml:"template,omitempty"`
	// RetryOf is the run this one retries.
	RetryOf string `json:"retryOf,omitempty" yaml:"retryOf,omitempty"`
	// Reason says why the run was started; hidden from who may not run.
	Reason string `json:"reason,omitempty" yaml:"reason,omitempty"`
	// ApprovalReasons say why the run waited for approval: rules, or whoever
	// started it asked. An older server does not say.
	ApprovalReasons []ApprovalReason `json:"approvalReasons,omitempty" yaml:"approvalReasons,omitempty"`
	// LeftOut are the hosts left out of the run when it was started.
	LeftOut []LeftOutHost `json:"leftOut,omitempty" yaml:"leftOut,omitempty"`
}

// ApprovalReason is one reason for a run to wait: program (Program is on the
// server's list), program_unknown, hosts (more than MoreThan), root or asked.
type ApprovalReason struct {
	Code     string `json:"code" yaml:"code"`
	Program  string `json:"program,omitempty" yaml:"program,omitempty"`
	MoreThan int    `json:"moreThan,omitempty" yaml:"moreThan,omitempty"`
	// Environments are where whoever asked may not run, with the code "role".
	Environments []string `json:"environments,omitempty" yaml:"environments,omitempty"`
}

// OperationApproval is the approval record of a run that needed one.
type OperationApproval struct {
	ExpiresAt       time.Time  `json:"expiresAt" yaml:"expiresAt"`
	Decision        string     `json:"decision,omitempty" yaml:"decision,omitempty"`
	DecidedByUserID int        `json:"decidedByUserId,omitempty" yaml:"decidedByUserId,omitempty"`
	DecidedAt       *time.Time `json:"decidedAt,omitempty" yaml:"decidedAt,omitempty"`
	// Note says of a decision "confirmed" why the only owner could make it.
	Note string `json:"note,omitempty" yaml:"note,omitempty"`
}

type OperationStatus struct {
	State       string             `json:"state" yaml:"state"`
	Approval    *OperationApproval `json:"approval,omitempty" yaml:"approval,omitempty"`
	CancelAsked bool               `json:"cancelAsked,omitempty" yaml:"cancelAsked,omitempty"`
	Conditions  []Condition        `json:"conditions,omitempty" yaml:"conditions,omitempty"`
	Targets     []OperationTarget  `json:"targets" yaml:"targets"`
}

type OperationTarget struct {
	Spec     OperationTargetSpec `json:"spec" yaml:"spec"`
	State    string              `json:"state" yaml:"state"`
	Result   *TargetResult       `json:"result,omitempty" yaml:"result,omitempty"`
	Progress *TargetProgress     `json:"progress,omitempty" yaml:"progress,omitempty"`
	// Attempts counts the tries of a run sent with retry.
	Attempts int `json:"attempts,omitempty" yaml:"attempts,omitempty"`
}

// TargetProgress is a running detached target's progress (no output).
type TargetProgress struct {
	StdoutBytes   int64      `json:"stdoutBytes" yaml:"stdoutBytes"`
	StderrBytes   int64      `json:"stderrBytes" yaml:"stderrBytes"`
	LastContactAt *time.Time `json:"lastContactAt,omitempty" yaml:"lastContactAt,omitempty"`
	Polls         int        `json:"polls" yaml:"polls"`
	CancelReason  string     `json:"cancelReason,omitempty" yaml:"cancelReason,omitempty"`
}

// TargetOutput is one stream of one target's output from an offset.
type TargetOutput struct {
	OperationID string `json:"operationId" yaml:"operationId"`
	HostID      string `json:"hostId" yaml:"hostId"`
	Stream      string `json:"stream" yaml:"stream"`
	State       string `json:"state" yaml:"state"`
	Live        bool   `json:"live" yaml:"live"`
	Text        string `json:"text" yaml:"text"`
	From        int64  `json:"from" yaml:"from"`
	Next        int64  `json:"next" yaml:"next"`
	Bytes       int64  `json:"bytes" yaml:"bytes"`
	Truncated   bool   `json:"truncated" yaml:"truncated"`
}

type OperationTargetSpec struct {
	HostID      string `json:"hostId" yaml:"hostId"`
	DisplayName string `json:"displayName" yaml:"displayName"`
}

type TargetResult struct {
	ExitCode    *int   `json:"exitCode,omitempty" yaml:"exitCode,omitempty"`
	Output      string `json:"output,omitempty" yaml:"output,omitempty"`
	Stdout      string `json:"stdout,omitempty" yaml:"stdout,omitempty"`
	Stderr      string `json:"stderr,omitempty" yaml:"stderr,omitempty"`
	StdoutBytes int64  `json:"stdoutBytes,omitempty" yaml:"stdoutBytes,omitempty"`
	StderrBytes int64  `json:"stderrBytes,omitempty" yaml:"stderrBytes,omitempty"`
	Truncated   bool   `json:"truncated,omitempty" yaml:"truncated,omitempty"`
	ErrorClass  string `json:"errorClass,omitempty" yaml:"errorClass,omitempty"`
	// Explanation says what ErrorClass means; nil from a server that does not say.
	Explanation *CodeExplanation `json:"explanation,omitempty" yaml:"explanation,omitempty"`
}

// OperationSummary is the list view of an Operation (no output).
type OperationSummary struct {
	ID              string         `json:"id" yaml:"id"`
	Task            string         `json:"task" yaml:"task"`
	State           string         `json:"state" yaml:"state"`
	CancelRequested bool           `json:"cancelRequested,omitempty" yaml:"cancelRequested,omitempty"`
	CreatedAt       time.Time      `json:"createdAt" yaml:"createdAt"`
	StartedAt       *time.Time     `json:"startedAt,omitempty" yaml:"startedAt,omitempty"`
	FinishedAt      *time.Time     `json:"finishedAt,omitempty" yaml:"finishedAt,omitempty"`
	Targets         map[string]int `json:"targets" yaml:"targets"`
	// ApprovalDecision is approved, rejected or expired once a run that needed
	// approval has one. A server that predates it does not send it.
	ApprovalDecision string `json:"approvalDecision,omitempty" yaml:"approvalDecision,omitempty"`
	// CreatedBy is who started it; nil from a server that does not say.
	CreatedBy *OperationActor `json:"createdBy,omitempty" yaml:"createdBy,omitempty"`
	// CreatedByName is that person's name, when the caller may know it.
	CreatedByName string `json:"createdByName,omitempty" yaml:"createdByName,omitempty"`
	// ScheduleID is set on a run that a schedule started.
	ScheduleID string `json:"scheduleId,omitempty" yaml:"scheduleId,omitempty"`
	// Title is the command, cut when long. TitleHidden says there is one that
	// the caller may not see. A server that predates them sends neither.
	Title       string `json:"title,omitempty" yaml:"title,omitempty"`
	TitleHidden bool   `json:"titleHidden,omitempty" yaml:"titleHidden,omitempty"`
	// Template is set when a run template built the run.
	Template *RunTemplateRef `json:"template,omitempty" yaml:"template,omitempty"`
}

// OperationActor is the person behind a run, and the API token it came from.
type OperationActor struct {
	UserID     int `json:"userId" yaml:"userId"`
	APITokenID int `json:"apiTokenId,omitempty" yaml:"apiTokenId,omitempty"`
}

// OperationQuery filters GET /managed/operations.
type OperationQuery struct {
	State  string
	HostID string
	Cursor string
	Limit  int
}

func (c *HTTPClient) PreviewTargets(ctx context.Context, rule TargetRule) (*TargetSet, error) {
	var set TargetSet
	if err := c.request(ctx, http.MethodPost, managedPath("operations", "preview"), map[string]any{"targets": rule}, &set); err != nil {
		return nil, err
	}
	return &set, nil
}

// PreviewRun is PreviewTargets for a task: the server names apart, in LeftOut,
// the hosts that cannot run it. An older server refuses the unknown field.
func (c *HTTPClient) PreviewRun(ctx context.Context, rule TargetRule, task string) (*TargetSet, error) {
	var set TargetSet
	if err := c.request(ctx, http.MethodPost, managedPath("operations", "preview"), map[string]any{"targets": rule, "task": task}, &set); err != nil {
		return nil, err
	}
	return &set, nil
}

func idempotencyHeader(key string) http.Header {
	if key == "" {
		return nil
	}
	return http.Header{"Idempotency-Key": {key}}
}

func (c *HTTPClient) SubmitOperation(ctx context.Context, input OperationInput) (*Operation, error) {
	var op Operation
	input.ConfirmEnvironment = c.confirmedEnvs()
	if err := c.requestWithHeaders(ctx, http.MethodPost, managedPath("operations"), idempotencyHeader(input.IdempotencyKey), input, &op); err != nil {
		return nil, err
	}
	return &op, nil
}

func (c *HTTPClient) GetOperation(ctx context.Context, id string) (*Operation, error) {
	var op Operation
	if err := c.get(ctx, managedPath("operations", id), &op); err != nil {
		return nil, err
	}
	return &op, nil
}

// TargetOutput reads one stream of one target's output from byte offset
// from; follow it by asking again from the reply's Next while Live.
func (c *HTTPClient) TargetOutput(ctx context.Context, operationID, hostID, stream string, from int64) (*TargetOutput, error) {
	var out TargetOutput
	path := withQuery(managedPath("operations", operationID, "targets", hostID, "output"),
		url.Values{"stream": {stream}, "from": {strconv.FormatInt(from, 10)}})
	if err := c.get(ctx, path, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ExportOperation reads a finished run with its stored output (ADR-066).
func (c *HTTPClient) ExportOperation(ctx context.Context, id string) (json.RawMessage, error) {
	var document json.RawMessage
	if err := c.get(ctx, managedPath("operations", id, "export"), &document); err != nil {
		return nil, err
	}
	return document, nil
}

// ApproveOperation releases a run that waits for approval (ADR-066).
// roleMissingIn are the environments where whoever asked may not run, as the
// owner was shown them: the server refuses when one is not among them (ADR-139).
func (c *HTTPClient) ApproveOperation(ctx context.Context, id string, roleMissingIn []string) (*Operation, error) {
	var op Operation
	var input any
	if len(roleMissingIn) > 0 {
		input = struct {
			RoleMissingIn []string `json:"roleMissingIn"`
		}{roleMissingIn}
	}
	if err := c.request(ctx, http.MethodPost, managedPath("operations", id, "approve"), input, &op); err != nil {
		return nil, err
	}
	return &op, nil
}

// RejectOperation cancels a run that waits for approval.
func (c *HTTPClient) RejectOperation(ctx context.Context, id string) (*Operation, error) {
	var op Operation
	if err := c.request(ctx, http.MethodPost, managedPath("operations", id, "reject"), nil, &op); err != nil {
		return nil, err
	}
	return &op, nil
}

func (c *HTTPClient) CancelOperation(ctx context.Context, id string) (*Operation, error) {
	var op Operation
	if err := c.request(ctx, http.MethodPost, managedPath("operations", id, "cancel"), nil, &op); err != nil {
		return nil, err
	}
	return &op, nil
}

func (c *HTTPClient) ListOperations(ctx context.Context, query OperationQuery) (Page[OperationSummary], error) {
	values := url.Values{}
	for key, value := range map[string]string{"state": query.State, "host": query.HostID, "cursor": query.Cursor} {
		if value != "" {
			values.Set(key, value)
		}
	}
	if query.Limit > 0 {
		values.Set("limit", strconv.Itoa(query.Limit))
	}
	var page Page[OperationSummary]
	err := c.get(ctx, withQuery(managedPath("operations"), values), &page)
	return page, err
}
