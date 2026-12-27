package managedresource

import (
	"context"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
)

// workflowRequest carries the document as YAML or JSON text (ADR-088 §1).
type workflowRequest struct {
	Name     string `json:"name"`
	Document string `json:"document"`
}

type workflowVersionRequest struct {
	// ExpectedVersion is the latest version the caller saw.
	ExpectedVersion uint64 `json:"expectedVersion"`
	Document        string `json:"document"`
}

// workflowRunRequest says which version runs on which Hosts, and how. Exactly
// one of hostIds and targets names the Hosts.
type workflowRunRequest struct {
	resource.WorkflowRunSettings
	// ConfirmEnvironment names every protected environment the Hosts are in.
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
}

type workflowRunResumeRequest struct {
	ConfirmEnvironment domain.ConfirmEnvironment `json:"confirmEnvironment,omitempty" swaggertype:"array,string"`
}

// workflowRunDecisionRequest names what a decision is about.
type workflowRunDecisionRequest struct {
	// StepID is the approval step; left out, the approval before the first step.
	StepID string `json:"stepId,omitempty"`
}

// @Summary List workflows
// @Description Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.Workflow]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows [get]
func (h *Handler) ListWorkflows(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.Workflow], error) {
		return h.workflows.ListWorkflows(ctx, p, resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Create a workflow
// @Description Stores the document, YAML or JSON text, as version 1 (ADR-088). Nothing runs. Needs runs:execute; audited. Commands must pass the execution setting and allow list.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body workflowRequest true "Request"
// @Success 201 {object} resource.Workflow
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows [post]
func (h *Handler) CreateWorkflow(c echo.Context) error {
	var request workflowRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*resource.Workflow, error) {
		return h.workflows.CreateWorkflow(ctx, p, request.Name, []byte(request.Document))
	})
}

// @Summary Get a workflow
// @Description Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID or name"
// @Success 200 {object} resource.Workflow
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id} [get]
func (h *Handler) GetWorkflow(c echo.Context) error {
	return call(c, http.StatusOK, nil, func(ctx context.Context, p domain.Principal) (*resource.Workflow, error) {
		return h.workflows.GetWorkflow(ctx, p, c.Param("id"))
	})
}

// @Summary List the versions of a workflow
// @Description Without their documents. Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID or name"
// @Param cursor query int false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.WorkflowVersion]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id}/versions [get]
func (h *Handler) ListWorkflowVersions(c echo.Context) error {
	var limit int
	var after uint64
	return call(c, http.StatusOK, all(queryInt(c, "limit", &limit), queryUint(c, "cursor", &after)),
		func(ctx context.Context, p domain.Principal) (*resource.Page[resource.WorkflowVersion], error) {
			return h.workflows.ListWorkflowVersions(ctx, p, c.Param("id"), after, limit)
		})
}

// @Summary Publish a workflow version
// @Description Versions are immutable and a run keeps the one it started with. Needs runs:execute; audited. A stale expectedVersion is refused with 409.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID"
// @Param request body workflowVersionRequest true "Request"
// @Success 201 {object} resource.WorkflowVersion
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id}/versions [post]
func (h *Handler) PublishWorkflowVersion(c echo.Context) error {
	var id resource.ID
	var request workflowVersionRequest
	return call(c, http.StatusCreated, all(pathID(c, &id), bind(c, &request)), func(ctx context.Context, p domain.Principal) (*resource.WorkflowVersion, error) {
		return h.workflows.PublishWorkflowVersion(ctx, p, id, request.ExpectedVersion, []byte(request.Document))
	})
}

// @Summary Get a workflow version with its canonical document
// @Description Needs operations:read. Without runs:execute, arguments, task inputs and the digest are left out.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID or name"
// @Param number path int true "Version number"
// @Success 200 {object} resource.WorkflowVersion
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id}/versions/{number} [get]
func (h *Handler) GetWorkflowVersion(c echo.Context) error {
	var number uint64
	return call(c, http.StatusOK, func() (err error) {
		number, err = strconv.ParseUint(c.Param("number"), 10, 63)
		return err
	}, func(ctx context.Context, p domain.Principal) (*resource.WorkflowVersion, error) {
		return h.workflows.GetWorkflowVersion(ctx, p, c.Param("id"), number)
	})
}

// @Summary List the runs of a workflow
// @Description Newest first. Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID or name"
// @Param cursor query string false "nextCursor of the previous page"
// @Param limit query int false "Page size, at most 500"
// @Success 200 {object} resource.Page[resource.WorkflowRunSummary]
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id}/runs [get]
func (h *Handler) ListWorkflowRuns(c echo.Context) error {
	var limit int
	return call(c, http.StatusOK, queryInt(c, "limit", &limit), func(ctx context.Context, p domain.Principal) (*resource.Page[resource.WorkflowRunSummary], error) {
		return h.runs.ListWorkflowRuns(ctx, p, c.Param("id"), resource.ID(c.QueryParam("cursor")), limit)
	})
}

// @Summary Start a workflow run
// @Description Fixes the version, Hosts, batches and reviewed plans, and sends nothing: the Control Manager starts the steps. version 0 or absent means the latest. plans has one reviewed plan, by ID and hash, for each assignment an apply or health_check step names. A run that needs approval waits in pending_approval. Needs runs:execute, and confirmEnvironment for the protected environments of the Hosts; audited. 409 when a Host is in an unfinished run, which the message names, or an assignment changed or has an unfinished apply.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow ID or name"
// @Param request body workflowRunRequest true "Request"
// @Param Idempotency-Key header string false "1-128 of A-Z a-z 0-9 . _ : -. Repeating it returns the first run in its current state and starts nothing (409 idempotency_key_reused for a different request). Require idempotencyKey in the reply: older servers ignore the header."
// @Success 201 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflows/{id}/runs [post]
func (h *Handler) StartWorkflowRun(c echo.Context) error {
	var request workflowRunRequest
	return call(c, http.StatusCreated, bind(c, &request), func(ctx context.Context, p domain.Principal) (*service.WorkflowRunView, error) {
		// Permission first: a reader learns nothing about the request's shape.
		if !p.AllowsSomewhere(domain.PermissionRunsExecute) {
			return nil, domain.ErrPermissionDenied
		}
		ctx = domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment)
		var run *resource.WorkflowRun
		var err error
		switch keys := c.Request().Header.Values(idempotencyHeader); len(keys) {
		case 0:
			run, err = h.runs.StartWorkflowRun(ctx, p, c.Param("id"), request.WorkflowRunSettings)
		case 1:
			run, err = h.runs.StartWorkflowRunIdempotent(ctx, p, keys[0], c.Param("id"), request.WorkflowRunSettings)
		default:
			return nil, domainInput("send one Idempotency-Key")
		}
		if err != nil {
			return nil, err
		}
		return h.runs.GetWorkflowRunStatus(ctx, p, run.ID)
	})
}

// @Summary Get a workflow run
// @Description State, reason for a pause or abort, batches, and for each stage, step and Host the state, the reason for a failure or skip, timing and the Operation. Needs operations:read.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id} [get]
func (h *Handler) GetWorkflowRun(c echo.Context) error {
	var id resource.ID
	return call(c, http.StatusOK, pathID(c, &id), func(ctx context.Context, p domain.Principal) (*service.WorkflowRunView, error) {
		return h.runs.GetWorkflowRunStatus(ctx, p, id)
	})
}

// @Summary Pause a workflow run
// @Description Starts no further step; Operations already created go on. Needs runs:execute; audited. 409 unless the run is running.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id}/pause [post]
func (h *Handler) PauseWorkflowRun(c echo.Context) error {
	var id resource.ID
	return h.changeWorkflowRun(c, &id, pathID(c, &id), h.runs.PauseWorkflowRun)
}

// @Summary Resume a paused workflow run
// @Description Goes on from where it stopped with a new failure count, acting for the caller. Needs runs:execute, and confirmEnvironment for the protected environments of the Hosts with steps left; audited. 409 unless the run is paused and within its 24 hour lifetime.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Param request body workflowRunResumeRequest true "Confirmation"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id}/resume [post]
func (h *Handler) ResumeWorkflowRun(c echo.Context) error {
	var id resource.ID
	var request workflowRunResumeRequest
	return h.changeWorkflowRun(c, &id, all(pathID(c, &id), bind(c, &request)),
		func(ctx context.Context, p domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
			return h.runs.ResumeWorkflowRun(domain.WithConfirmedEnvironments(ctx, request.ConfirmEnvironment), p, id)
		})
}

// @Summary Abort a workflow run
// @Description Ends the run; Operations already created are not cancelled, and no compensation is sent. Needs runs:execute; audited. 409 when it is already completed or aborted.
// @Tags Managed
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id}/abort [post]
func (h *Handler) AbortWorkflowRun(c echo.Context) error {
	var id resource.ID
	return h.changeWorkflowRun(c, &id, pathID(c, &id), h.runs.AbortWorkflowRun)
}

// @Summary Approve a workflow run
// @Description Approves what the run waits for: before its first step (no stepId), or the named approval step. Needs runs:approve, by someone other than whoever created or last resumed the run, or by the only owner with a fresh code; audited. 409 when it waits for something else.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Param Machinarchy-Code header string false "Fresh code of the authenticator app, only for the only owner, who confirms a run of their own or of an account they set up (ADR-123). Without it: 403 fresh_code_required, and nothing has changed. A recovery code is refused."
// @Param request body workflowRunDecisionRequest false "Step"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id}/approve [post]
func (h *Handler) ApproveWorkflowRun(c echo.Context) error {
	return h.decideWorkflowRun(c, h.runs.ApproveWorkflowRun)
}

// @Summary Reject a workflow run
// @Description Aborts a run that waits for approval; changes already made stay. Needs runs:approve, by someone other than whoever created or last resumed the run; audited. 409 when it waits for something else.
// @Tags Managed
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param id path string true "Workflow run ID"
// @Param request body workflowRunDecisionRequest false "Step"
// @Success 200 {object} service.WorkflowRunView
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/managed/workflow-runs/{id}/reject [post]
func (h *Handler) RejectWorkflowRun(c echo.Context) error {
	return h.decideWorkflowRun(c, h.runs.RejectWorkflowRun)
}

// decideWorkflowRun serves approve and reject.
func (h *Handler) decideWorkflowRun(c echo.Context,
	decide func(context.Context, domain.Principal, resource.ID, string) (*resource.WorkflowRun, error)) error {
	var id resource.ID
	var request workflowRunDecisionRequest
	return h.changeWorkflowRun(c, &id, all(pathID(c, &id), bind(c, &request)),
		func(ctx context.Context, p domain.Principal, id resource.ID) (*resource.WorkflowRun, error) {
			return decide(ctx, p, id, request.StepID)
		})
}

// changeWorkflowRun does change and answers with the run as it then is. id is
// filled by parse.
func (h *Handler) changeWorkflowRun(c echo.Context, id *resource.ID, parse func() error,
	change func(context.Context, domain.Principal, resource.ID) (*resource.WorkflowRun, error)) error {
	return call(c, http.StatusOK, parse, func(ctx context.Context, p domain.Principal) (*service.WorkflowRunView, error) {
		if _, err := change(ctx, p, *id); err != nil {
			return nil, err
		}
		return h.runs.GetWorkflowRunStatus(ctx, p, *id)
	})
}
