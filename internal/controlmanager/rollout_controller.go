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

// RolloutResourceKind is the kind of the keys of the rollout controller; it is
// the owner kind of a rollout's Operations, so a finished one wakes it.
const RolloutResourceKind ResourceKind = resource.RolloutOwnerKind

const (
	// rolloutResync finds the rollouts nobody woke.
	rolloutResync = 15 * time.Second
	// rolloutRequeue is how soon a rollout is looked at again; rolloutIdle
	// bounds how late one that releases nothing notices its expiry.
	rolloutRequeue     = 5 * time.Second
	rolloutIdle        = 30 * time.Second
	rolloutStepTimeout = time.Minute
)

// RolloutControllerDependencies are what a RolloutController works with.
type RolloutControllerDependencies struct {
	Rollouts interface {
		ListActiveConfigRolloutKeys(ctx context.Context, after resource.ConfigRolloutKey, limit int) ([]resource.ConfigRolloutKey, error)
	}
	// Stepper decides and writes one step (service.ManagedResourceService).
	Stepper interface {
		StepConfigRollout(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.ConfigRollout, bool, error)
	}
	Logger *slog.Logger
}

// RolloutController releases the batches of config rollouts and pauses them
// (ADR-085). The engine's lease per rollout only saves work: a step is written
// so that two cannot both release a batch.
type RolloutController struct {
	deps RolloutControllerDependencies
	now  func() time.Time
}

// NewRolloutController builds a RolloutController. Logger may be nil.
func NewRolloutController(deps RolloutControllerDependencies) (*RolloutController, error) {
	if deps.Rollouts == nil || deps.Stepper == nil {
		return nil, errors.New("the rollout controller needs the rollouts and a way to advance them")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	return &RolloutController{deps: deps, now: time.Now}, nil
}

func (*RolloutController) Name() string       { return "rollout" }
func (*RolloutController) Kind() ResourceKind { return RolloutResourceKind }

// Settings are the controller's own engine settings.
func (*RolloutController) Settings() ControllerConfig {
	return ControllerConfig{Workers: 1, StepTimeout: rolloutStepTimeout, ResyncInterval: rolloutResync,
		RetryBaseDelay: time.Second, RetryMaxDelay: rolloutIdle}
}

// List pages through the active rollouts of every workspace.
func (c *RolloutController) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	rollouts, err := c.deps.Rollouts.ListActiveConfigRolloutKeys(ctx,
		resource.ConfigRolloutKey{WorkspaceID: after.WorkspaceID, ID: resource.ID(after.ID)}, limit)
	if err != nil {
		return nil, err
	}
	keys := make([]ResourceKey, 0, len(rollouts))
	for _, rollout := range rollouts {
		keys = append(keys, ResourceKey{Kind: RolloutResourceKind, WorkspaceID: rollout.WorkspaceID, ID: string(rollout.ID)})
	}
	return keys, nil
}

// Reconcile advances the rollout and asks to run again while it has more to do.
func (c *RolloutController) Reconcile(ctx context.Context, key ResourceKey) (ReconcileResult, error) {
	id, err := resource.ParseResourceID(key.ID)
	if err != nil {
		return ReconcileResult{}, Permanent(err)
	}
	rollout, changed, err := c.deps.Stepper.StepConfigRollout(ctx, key.WorkspaceID, id, c.now())
	if err != nil {
		return ReconcileResult{}, fmt.Errorf("advance config rollout %s: %w", id, err)
	}
	if rollout == nil {
		// Gone, or someone else wrote first; the resync finds it if it is not.
		return ReconcileResult{}, nil
	}
	if changed {
		c.deps.Logger.Info("config rollout advanced", "rollout_id", id, "workspace_id", key.WorkspaceID, "state", rollout.State,
			"released_batch", rollout.ReleasedBatch, "failures", rollout.TotalFailures, "reason", rollout.Reason)
	}
	switch {
	case rollout.State == resource.RolloutRunning || rollout.Unreported():
		return ReconcileResult{RequeueAfter: rolloutRequeue}, nil
	case rollout.State.Final():
		return ReconcileResult{}, nil
	}
	return ReconcileResult{RequeueAfter: rolloutIdle}, nil
}
