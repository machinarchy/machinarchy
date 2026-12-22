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

// OperationResourceKind is the kind of the keys of the Operation controller;
// it is the subject kind of Operation events.
const OperationResourceKind ResourceKind = "operation"

const (
	// DefaultTargetLeaseTTL is how long a dispatched target stays with its
	// dispatcher without a renewal before it counts as lost.
	DefaultTargetLeaseTTL = 2 * time.Minute
	// operationRequeue is how soon an active Operation is looked at again;
	// operationResync finds the Operations nobody woke.
	operationRequeue = 500 * time.Millisecond
	operationResync  = time.Second
	// operationApprovalRequeue bounds the drift of a pending approval.
	operationApprovalRequeue = 30 * time.Second
	operationStepTimeout     = 30 * time.Second
	operationRatePerSecond   = 200
	finishAttempts           = 8
)

// OperationControllerDependencies are what an OperationController works with.
type OperationControllerDependencies struct {
	Operations interface {
		resource.OperationStore
		resource.DispatchRepository
		resource.OperationApprovalRepository
	}
	Dispatcher      resource.Dispatcher
	ExecutionPolicy func() domain.ExecutionPolicy
	Logger          *slog.Logger
	// LeaseTTL is the target lease written with a dispatch (default
	// DefaultTargetLeaseTTL).
	LeaseTTL time.Duration
}

// OperationController owns the Operation lifecycle (ADR-074 §3): it starts
// queued Operations, expires approvals, applies deadlines, propagates
// cancellation, dispatches each target attempt at most once and finishes the
// Operation. Every step is short, level-triggered and does no remote I/O.
type OperationController struct {
	deps OperationControllerDependencies
	now  func() time.Time
}

func NewOperationController(deps OperationControllerDependencies) (*OperationController, error) {
	if deps.Operations == nil || deps.Dispatcher == nil || deps.ExecutionPolicy == nil {
		return nil, errors.New("operation controller requires persistence, a dispatcher and a policy")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.LeaseTTL <= 0 {
		deps.LeaseTTL = DefaultTargetLeaseTTL
	}
	return &OperationController{deps: deps, now: time.Now}, nil
}

func (*OperationController) Name() string       { return "operation" }
func (*OperationController) Kind() ResourceKind { return OperationResourceKind }

// Settings are the controller's queue settings; zero fields take the
// engine's.
func (*OperationController) Settings() ControllerConfig {
	return ControllerConfig{ResyncInterval: operationResync, StepTimeout: operationStepTimeout,
		RateLimitPerSecond: operationRatePerSecond, RateBurst: operationRatePerSecond}
}

func (c *OperationController) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	keys, err := c.deps.Operations.ListActiveOperationKeys(ctx,
		resource.OperationKey{WorkspaceID: after.WorkspaceID, ID: resource.ID(after.ID)}, c.now().UTC(), limit)
	if err != nil {
		return nil, err
	}
	result := make([]ResourceKey, len(keys))
	for i, key := range keys {
		result[i] = ResourceKey{Kind: OperationResourceKind, WorkspaceID: key.WorkspaceID, ID: string(key.ID)}
	}
	return result, nil
}

func (c *OperationController) Reconcile(ctx context.Context, key ResourceKey) (ReconcileResult, error) {
	operation := resource.OperationKey{WorkspaceID: key.WorkspaceID, ID: resource.ID(key.ID)}
	result, err := c.step(ctx, operation)
	switch {
	case errors.Is(err, resource.ErrOperationNotFound):
		return ReconcileResult{}, nil
	case errors.Is(err, resource.ErrConflict), errors.Is(err, resource.ErrOperationFinished):
		return ReconcileResult{RequeueAfter: operationRequeue}, nil // someone else wrote first
	}
	return result, err
}

// Settle runs one step outside the engine: a stopping dispatcher uses it so
// that what it interrupted is finished before the process ends.
func (c *OperationController) Settle(ctx context.Context, key resource.OperationKey) {
	if _, err := c.Reconcile(ctx, ResourceKey{Kind: OperationResourceKind, WorkspaceID: key.WorkspaceID, ID: string(key.ID)}); err != nil {
		c.deps.Logger.Warn("settle Operation failed", "operation_id", key.ID, "error", err)
	}
}

func (c *OperationController) step(ctx context.Context, key resource.OperationKey) (ReconcileResult, error) {
	state, err := c.deps.Operations.GetDispatchState(ctx, key.WorkspaceID, key.ID)
	if err != nil {
		return ReconcileResult{}, err
	}
	switch state.State { //nolint:exhaustive // finished Operations need no work
	case resource.OperationPendingApproval:
		return c.expireApproval(ctx, key)
	case resource.OperationQueued:
		return c.start(ctx, key)
	case resource.OperationRunning, resource.OperationCancelRequested:
		return c.progress(ctx, key, state)
	}
	return ReconcileResult{}, nil
}

func (c *OperationController) expireApproval(ctx context.Context, key resource.OperationKey) (ReconcileResult, error) {
	now := c.now().UTC()
	expired, err := resource.ExpireApprovalOf(ctx, c.deps.Operations, c.deps.Operations, key, now)
	if err != nil {
		return ReconcileResult{}, err
	}
	if !expired {
		return ReconcileResult{RequeueAfter: operationApprovalRequeue}, nil
	}
	c.deps.Logger.Info("pending run cancelled: approval window closed", "operation_id", key.ID)
	return ReconcileResult{}, nil
}

func (c *OperationController) start(ctx context.Context, key resource.OperationKey) (ReconcileResult, error) {
	op, err := c.deps.Operations.GetOperation(ctx, key.WorkspaceID, key.ID)
	if err != nil || op.Status.State != resource.OperationQueued {
		return ReconcileResult{}, err
	}
	expected := op.Revision
	if now := c.now(); op.Spec.Deadline != nil && !now.Before(*op.Spec.Deadline) {
		if err := op.Finish(resource.OperationTimedOut, now); err != nil {
			return ReconcileResult{}, err
		}
		return ReconcileResult{}, c.deps.Operations.UpdateOperation(ctx, op, expected)
	}
	if err := op.Start(c.now()); err != nil {
		return ReconcileResult{}, err
	}
	if err := c.deps.Operations.UpdateOperation(ctx, op, expected); err != nil {
		return ReconcileResult{}, err
	}
	state, err := c.deps.Operations.GetDispatchState(ctx, key.WorkspaceID, key.ID)
	if err != nil {
		return ReconcileResult{}, err
	}
	return c.progress(ctx, key, state)
}

// targetCount sums up one dispatch state.
type targetCount struct {
	pending, running, inFlight int
	// interrupted is why a dispatcher could not report a target, or "".
	interrupted string
}

func count(state resource.DispatchState, now time.Time) targetCount {
	var n targetCount
	for _, target := range state.Targets {
		switch target.State { //nolint:exhaustive // other finished targets are not counted
		case resource.TargetPending:
			n.pending++
		case resource.TargetRunning:
			n.running++
			// A detached launch or stored agent command holds its place until
			// it is final, not only while the dispatcher's lease is live.
			if target.External || target.LeaseExpiresAt.After(now) {
				n.inFlight++
			}
		case resource.TargetInterrupted:
			if target.ErrorClass == resource.ErrorClassDispatchLost || target.ErrorClass == resource.ErrorClassWorkerStopped {
				n.interrupted = string(target.ErrorClass)
			}
		}
	}
	return n
}

// progress moves a Running or CancelRequested Operation forward.
//
//nolint:gocognit // predates the limit; split when next reworked
func (c *OperationController) progress(ctx context.Context, key resource.OperationKey, state resource.DispatchState) (ReconcileResult, error) {
	again := ReconcileResult{RequeueAfter: operationRequeue}
	now := c.now().UTC()
	cancelled := state.State == resource.OperationCancelRequested
	if cancelled {
		c.deps.Dispatcher.CancelOperation(ctx, key)
	}
	changed := false
	for _, target := range state.Targets {
		var err error
		switch {
		case cancelled && target.State == resource.TargetPending:
			err = c.deps.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
				WorkspaceID: key.WorkspaceID,
				OperationID: key.ID,
				HostID:      target.HostID,
				State:       resource.TargetCancelled,
				Result:      &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled},
			})
		case target.State == resource.TargetRunning && !target.External && !target.LeaseExpiresAt.After(now) && target.Attempt > 0:
			// Its dispatcher stopped reporting: what it did is unknown, so it
			// is never run again.
			err = c.deps.Operations.ExpireTargetDispatch(ctx, resource.ExpireTargetDispatchCommand{
				WorkspaceID: key.WorkspaceID,
				OperationID: key.ID,
				HostID:      target.HostID,
				Attempt:     target.Attempt,
				Now:         now,
			})
			if err == nil {
				c.deps.Logger.Warn("Operation target lost its dispatcher", "operation_id", key.ID, "host_id", target.HostID)
			}
		default:
			continue
		}
		if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
			return again, err
		}
		changed = true
	}
	if changed {
		var err error
		if state, err = c.deps.Operations.GetDispatchState(ctx, key.WorkspaceID, key.ID); err != nil {
			return again, err
		}
	}
	n := count(state, now)
	if n.pending == 0 && n.running == 0 {
		return ReconcileResult{}, c.finish(ctx, key)
	}
	if n.pending == 0 || state.State != resource.OperationRunning {
		return again, nil
	}
	op, err := c.deps.Operations.GetOperation(ctx, key.WorkspaceID, key.ID)
	if err != nil || op.Status.State != resource.OperationRunning {
		return again, err
	}
	task := op.Spec.Task
	attached := task.IsCommand() && !task.Detached()
	if attached && n.interrupted != "" {
		// An attached run whose dispatcher was lost starts no further target.
		if n.running > 0 {
			return again, nil
		}
		return ReconcileResult{}, c.finishAs(ctx, key, resource.OperationInterrupted, n.interrupted)
	}
	if op.Spec.Deadline != nil && !now.Before(*op.Spec.Deadline) && task.IsCommand() {
		if attached {
			if n.running > 0 {
				return again, nil
			}
			return ReconcileResult{}, c.finishAs(ctx, key, resource.OperationTimedOut, string(resource.ErrorClassOperationDeadlineExceeded))
		}
		return again, c.failPending(ctx, op, resource.TargetTimedOut, resource.ErrorClassOperationDeadlineExceeded)
	}
	if err := task.CheckPolicy(c.deps.ExecutionPolicy()); err != nil {
		return again, c.failPending(ctx, op, resource.TargetFailed, resource.ErrorClassExecutionDenied)
	}
	return again, c.dispatch(ctx, op, state, n)
}

func (c *OperationController) failPending(ctx context.Context, op *resource.Operation, state resource.TargetState, class resource.ErrorClass) error {
	for _, target := range op.Status.Targets {
		if target.State != resource.TargetPending {
			continue
		}
		err := c.deps.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{
			WorkspaceID: op.WorkspaceID,
			OperationID: op.ID,
			HostID:      target.Spec.HostID,
			State:       state,
			Result:      &resource.TargetResult{ErrorClass: class},
		})
		if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
			return err
		}
	}
	return nil
}

// dispatch commits as many pending targets as the Operation's concurrency
// and the dispatcher's capacity allow, and hands each over after its commit;
// agent targets are committed with their command and need no handover.
func (c *OperationController) dispatch(ctx context.Context, op *resource.Operation, state resource.DispatchState, n targetCount) error {
	free := n.pending
	if op.Spec.Concurrency > 0 {
		free = op.Spec.Concurrency - n.inFlight
	}
	pending := make(map[resource.ID]bool, n.pending)
	for _, target := range state.Targets {
		pending[target.HostID] = target.State == resource.TargetPending
	}
	for _, target := range op.Spec.Targets {
		if free <= 0 || ctx.Err() != nil {
			return ctx.Err()
		}
		if !pending[target.HostID] {
			continue
		}
		slot, ok := c.deps.Dispatcher.Reserve(op)
		if !ok {
			return nil
		}
		queued, err := c.deps.Dispatcher.Enqueue(ctx, op, target)
		if err == nil && !queued {
			err = c.deps.Operations.StartTargetDispatch(ctx, resource.StartTargetDispatchCommand{
				WorkspaceID: op.WorkspaceID,
				OperationID: op.ID,
				HostID:      target.HostID,
				Owner:       c.deps.Dispatcher.DispatcherID(),
				LeaseUntil:  c.now().Add(c.deps.LeaseTTL),
			})
		}
		if err != nil {
			// Not committed, or not known to be: nothing is handed over. A
			// commit whose reply was lost ends as dispatch_lost.
			slot.Release()
			if errors.Is(err, resource.ErrOperationFinished) {
				return nil // cancelled, or another replica took it
			}
			return fmt.Errorf("dispatch target: %w", err)
		}
		if queued {
			slot.Release()
		} else {
			slot.Start(resource.Dispatch{Operation: op, Target: target, Attempt: 1})
		}
		free--
	}
	return nil
}

// finish finishes an Operation whose targets are all final.
func (c *OperationController) finish(ctx context.Context, key resource.OperationKey) error {
	op, err := c.deps.Operations.GetOperation(ctx, key.WorkspaceID, key.ID)
	if err != nil || op.IsTerminal() {
		return err
	}
	succeeded, denied := 0, 0
	for _, target := range op.Status.Targets {
		switch {
		case resource.TargetProgress(target.State) < 2:
			return nil
		case target.State == resource.TargetSucceeded:
			succeeded++
		case target.Result != nil && target.Result.ErrorClass == resource.ErrorClassExecutionDenied:
			denied++
		}
		if target.State == resource.TargetInterrupted && target.Result != nil && op.Spec.Task.IsCommand() && !op.Spec.Task.Detached() &&
			(target.Result.ErrorClass == resource.ErrorClassDispatchLost || target.Result.ErrorClass == resource.ErrorClassWorkerStopped) {
			return c.finishAs(ctx, key, resource.OperationInterrupted, string(target.Result.ErrorClass))
		}
	}
	switch {
	case op.Status.State == resource.OperationCancelRequested:
		return c.finishAs(ctx, key, resource.OperationCancelled, "cancelled")
	case denied == len(op.Status.Targets):
		return c.finishAs(ctx, key, resource.OperationFailed, "execution_denied")
	}
	final := resource.OperationPartiallySucceeded
	switch succeeded {
	case 0:
		final = resource.OperationFailed
	case len(op.Status.Targets):
		final = resource.OperationSucceeded
	}
	expected := op.Revision
	if err := op.Finish(final, c.now()); err != nil {
		return err
	}
	return c.deps.Operations.UpdateOperation(ctx, op, expected)
}

// finishAs finishes the Operation with a reason; unfinished targets take the
// matching state. A cancel requested meanwhile wins.
func (c *OperationController) finishAs(ctx context.Context, key resource.OperationKey, state resource.OperationState, reason string) error {
	var err error
	for range finishAttempts {
		var op *resource.Operation
		op, err = c.deps.Operations.GetOperation(ctx, key.WorkspaceID, key.ID)
		if err != nil || op.IsTerminal() {
			return err
		}
		if op.Status.State == resource.OperationCancelRequested {
			state, reason = resource.OperationCancelled, "cancelled"
		}
		expected := op.Revision
		if err = op.Finish(state, c.now()); err != nil {
			return err
		}
		op.Status.Conditions = []resource.Condition{{Type: "Execution", Status: resource.ConditionFalse, Reason: reason,
			ObservedGeneration: op.Revision, LastTransitionTime: c.now().UTC()}}
		if err = c.deps.Operations.UpdateOperation(ctx, op, expected); !errors.Is(err, resource.ErrConflict) {
			return err
		}
	}
	return err
}
