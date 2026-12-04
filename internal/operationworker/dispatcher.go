package operationworker

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The Worker is the Operation controller's Dispatcher (ADR-074 §3): it runs
// attempts the controller committed, holds each target's lease while it does,
// and never picks work of its own.

// DispatcherID implements resource.Dispatcher.
func (w *Worker) DispatcherID() string { return w.owner }

type slot struct {
	w  *Worker
	id resource.ID
}

// Reserve implements resource.Dispatcher: at most `workers` Operations have
// targets in this process at a time; each runs its own concurrency.
func (w *Worker) Reserve(op *resource.Operation) (resource.DispatchSlot, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.stopping || (w.busy[op.ID] == 0 && len(w.busy) >= w.workers) {
		return nil, false
	}
	w.busy[op.ID]++
	w.slots.Add(1)
	w.metrics.inProgress.Set(float64(len(w.busy)))
	return &slot{w: w, id: op.ID}, true
}

func (s *slot) Release() {
	w := s.w
	w.mu.Lock()
	if w.busy[s.id]--; w.busy[s.id] <= 0 {
		delete(w.busy, s.id)
	}
	w.metrics.inProgress.Set(float64(len(w.busy)))
	w.mu.Unlock()
	w.slots.Done()
}

func (s *slot) Start(d resource.Dispatch) {
	go func() {
		w := s.w
		key := resource.OperationKey{WorkspaceID: d.Operation.WorkspaceID, ID: d.Operation.ID}
		defer func() {
			w.mu.Lock()
			if w.stopping {
				w.unsettled[key] = true
			}
			w.mu.Unlock()
			s.Release()
			w.wake(key)
		}()
		defer w.isolateTargetPanic(context.WithoutCancel(w.base), key, d.Target.HostID)
		w.run(key, d)
	}()
}

func (w *Worker) run(key resource.OperationKey, d resource.Dispatch) {
	task := d.Operation.Spec.Task
	switch {
	case !task.IsCommand():
		w.dispatchTask(key, d)
	case task.Detached():
		w.launchDetached(key, d)
	default:
		w.runAttached(key, d)
	}
}

// lease keeps one target's lease while its remote work runs. The returned
// context ends when the worker stops or the lease cannot be kept: remote
// work stops as soon as ownership is uncertain.
func (w *Worker) lease(key resource.OperationKey, hostID resource.ID, attempt func() int) (context.Context, func()) {
	ctx, cancel := context.WithCancel(w.base)
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(w.leaseTTL / 4)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				err := w.progress.RenewTargetLease(ctx, key.WorkspaceID, key.ID, hostID, w.owner, attempt(), now.Add(w.leaseTTL))
				if err != nil {
					if ctx.Err() == nil && !errors.Is(err, resource.ErrOperationFinished) {
						w.deps.Logger.Warn("renew Operation target lease failed", "operation_id", key.ID, "host_id", hostID, "error", err)
					}
					cancel()
					return
				}
			}
		}
	}()
	return ctx, func() {
		close(stop)
		<-done
		cancel()
	}
}

// releaseLease marks a target whose outcome no longer depends on this
// process.
func (w *Worker) releaseLease(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int) {
	err := w.progress.ReleaseTargetLease(ctx, key.WorkspaceID, key.ID, hostID, w.owner, attempt)
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		w.deps.Logger.Warn("release Operation target lease failed", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
}

// CancelOperation implements resource.Dispatcher. Attached targets and fact
// collections watch the Operation's state themselves and detached ones are
// cancelled by the poller; agents need a command.
func (w *Worker) CancelOperation(ctx context.Context, key resource.OperationKey) {
	if !w.capabilityReady() {
		return
	}
	added, err := w.capabilities.AddCancelCommands(ctx, key.WorkspaceID, key.ID, time.Now().UTC(), w.deps.Agents.CommandLifetime())
	if err != nil {
		w.deps.Logger.Warn("record capability cancel commands failed", "operation_id", key.ID, "error", err)
		return
	}
	if added > 0 {
		w.nudgeRelay()
	}
}

// wake asks the controller to look at the Operation again.
func (w *Worker) wake(key resource.OperationKey) {
	if w.deps.Wake != nil {
		w.deps.Wake(key)
	}
}

// Cancel requests cancellation of an Operation.
func (w *Worker) Cancel(ctx context.Context, workspace int, id resource.ID) (*resource.Operation, error) {
	for range 8 {
		op, err := w.deps.Operations.GetOperation(ctx, workspace, id)
		if err != nil {
			return nil, err
		}
		if op.Status.CancelAsked {
			return op, nil
		}
		expected := op.Revision
		if err = op.RequestCancel(time.Now()); err != nil {
			return nil, err
		}
		if err = w.deps.Operations.UpdateOperation(ctx, op, expected); err == nil {
			w.wake(resource.OperationKey{WorkspaceID: workspace, ID: id})
			return op, nil
		}
		if !errors.Is(err, resource.ErrConflict) {
			return nil, fmt.Errorf("cancel Operation: %w", err)
		}
	}
	return nil, resource.ErrConflict
}
