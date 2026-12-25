package ssh

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// slotReserver is an executor whose connections are limited in number
// (hostaccess.SSHConnector.ReserveSlot).
type slotReserver interface {
	ReserveSlot(ctx context.Context) (hold func(context.Context) context.Context, release func(), err error)
}

// reserveSlot waits for a free SSH slot before anything with a time limit
// starts, so that waiting is not counted as running. The Operation's deadline,
// a cancel and ctx end the wait.
func (a *Adapter) reserveSlot(ctx context.Context, key resource.OperationKey, op *resource.Operation) (func(context.Context) context.Context, func(), error) {
	reserver, ok := a.deps.Executor.(slotReserver)
	if !ok {
		return func(parent context.Context) context.Context { return parent }, func() {}, nil
	}
	wait, stop := context.WithCancel(ctx)
	if op.Spec.Deadline != nil {
		wait, stop = context.WithDeadline(ctx, *op.Spec.Deadline)
	}
	var cancelled atomic.Bool
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		a.sink.WatchCancellation(wait, key, func() { cancelled.Store(true); stop() })
	}()
	hold, release, err := reserver.ReserveSlot(wait)
	stop()
	<-watched
	switch {
	case cancelled.Load():
		if err == nil {
			release()
		}
		return nil, nil, core.ErrCancelledBeforeStart
	case err != nil && op.Spec.Deadline != nil && !time.Now().Before(*op.Spec.Deadline):
		return nil, nil, core.ErrDeadlineBeforeStart
	}
	return hold, release, err
}

// launchLine is the context a detached launch waits for its slot in. A worker
// stop does not cut it off at once: it gets the time of one launch call to
// reach its slot, then nothing was sent. Cancel stops it; the returned
// function releases it.
func (a *Adapter) launchLine(ctx context.Context) (context.Context, func()) {
	waiting, stop := context.WithCancel(ctx)
	unregister := context.AfterFunc(a.sink.Base(), func() { time.AfterFunc(launchCallTimeout, stop) }) //nolint:contextcheck // the worker's own context, not the launch's
	return waiting, func() { unregister(); stop() }
}

// waitEnded is the outcome of a target whose wait before its start, for a slot
// or for the database, was ended by a cancel or by the Operation's deadline.
func waitEnded(err error) (resource.TargetState, *resource.TargetResult, bool) {
	switch {
	case errors.Is(err, core.ErrCancelledBeforeStart):
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled}, true
	case errors.Is(err, core.ErrDeadlineBeforeStart):
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassOperationDeadlineExceeded}, true
	}
	return "", nil, false
}

// notStarted is the outcome of a target whose wait for a slot ended. It is
// empty when ctx ended, as when the worker stops: the caller records that.
func notStarted(ctx context.Context, err error) (resource.TargetState, *resource.TargetResult) {
	if state, result, ended := waitEnded(err); ended {
		return state, result
	}
	if ctx.Err() != nil {
		return "", nil
	}
	return resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassConnectorAtCapacity}
}
