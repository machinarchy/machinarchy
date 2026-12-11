package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// WorkflowResourceKind is the kind of the keys of the workflow controller; it is
// the owner kind of a run's Operations, so a finished one wakes it.
const WorkflowResourceKind ResourceKind = resource.WorkflowRunOwnerKind

const (
	// workflowResync finds the runs nobody woke.
	workflowResync = 15 * time.Second
	// workflowRequeue is how soon a running run is looked at again;
	// workflowIdle bounds how late a waiting one notices its expiry.
	workflowRequeue     = 5 * time.Second
	workflowIdle        = 30 * time.Second
	workflowStepTimeout = time.Minute
)

// WorkflowControllerDependencies are what a WorkflowController works with.
type WorkflowControllerDependencies struct {
	Runs interface {
		ListActiveWorkflowRunKeys(ctx context.Context, after resource.WorkflowRunKey, limit int) ([]resource.WorkflowRunKey, error)
	}
	// Stepper decides and writes one step (service.ManagedResourceService).
	Stepper interface {
		StepWorkflowRun(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.WorkflowRun, bool, error)
	}
	Logger *slog.Logger
}

// WorkflowController takes workflow runs through their steps (ADR-088 §8). It
// does no remote I/O: every effect on a Host is an Operation. The engine's lease
// per run only saves work: a step is written so that it cannot start twice.
type WorkflowController struct {
	deps WorkflowControllerDependencies
	now  func() time.Time
}

// NewWorkflowController builds a WorkflowController. Logger may be nil.
func NewWorkflowController(deps WorkflowControllerDependencies) (*WorkflowController, error) {
	if deps.Runs == nil || deps.Stepper == nil {
		return nil, errors.New("the workflow controller needs the runs and a way to advance them")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &WorkflowController{deps: deps, now: time.Now}, nil
}

func (*WorkflowController) Name() string       { return "workflow" }
func (*WorkflowController) Kind() ResourceKind { return WorkflowResourceKind }

// Settings are the controller's own engine settings.
func (*WorkflowController) Settings() ControllerConfig {
	return ControllerConfig{Workers: 1, StepTimeout: workflowStepTimeout, ResyncInterval: workflowResync,
		RetryBaseDelay: time.Second, RetryMaxDelay: workflowIdle}
}

// List pages through the active runs of every workspace.
func (c *WorkflowController) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	runs, err := c.deps.Runs.ListActiveWorkflowRunKeys(ctx,
		resource.WorkflowRunKey{WorkspaceID: after.WorkspaceID, ID: resource.ID(after.ID)}, limit)
	if err != nil {
		return nil, err
	}
	keys := make([]ResourceKey, 0, len(runs))
	for _, run := range runs {
		keys = append(keys, ResourceKey{Kind: WorkflowResourceKind, WorkspaceID: run.WorkspaceID, ID: string(run.ID)})
	}
	return keys, nil
}

// Reconcile advances the run and asks to run again while it has more to do.
func (c *WorkflowController) Reconcile(ctx context.Context, key ResourceKey) (ReconcileResult, error) {
	id, err := resource.ParseResourceID(key.ID)
	if err != nil {
		return ReconcileResult{}, Permanent(err)
	}
	run, changed, err := c.deps.Stepper.StepWorkflowRun(ctx, key.WorkspaceID, id, c.now())
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("advance workflow run %s: %w", id, err)
	}
	if run == nil {
		// Gone, or someone else wrote first; the resync finds it if it is not.
		return ReconcileResult{}, nil
	}
	if changed {
		c.deps.Logger.Info("workflow run advanced", "run_id", id, "workspace_id", key.WorkspaceID, "state", run.State,
			"batch", run.Batch, "step", run.Step, "failures", run.TotalFailures, "reason", run.Reason)
	}
	switch {
	case run.State == resource.WorkflowRunRunning || run.Unreported():
		return ReconcileResult{RequeueAfter: workflowRequeue}, nil
	case run.State.Final():
		return ReconcileResult{}, nil
	}
	return ReconcileResult{RequeueAfter: workflowIdle}, nil
}
