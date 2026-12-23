package ssh

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// slotReserver is an executor whose connections are limited in number
// (hostaccess.SSHConnector.ReserveSlot).
type slotReserver interface {
	ReserveSlot(ctx context.Context) (hold func(context.Context) context.Context, release func(), err error)
}

var (
	errCancelledInLine = errors.New("cancelled while waiting for an SSH slot")
	errDeadlineInLine  = errors.New("the Operation deadline passed while waiting for an SSH slot")
)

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
		return nil, nil, errCancelledInLine
	case err != nil && op.Spec.Deadline != nil && !time.Now().Before(*op.Spec.Deadline):
		return nil, nil, errDeadlineInLine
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

// notStarted is the outcome of a target whose wait for a slot ended. It is
// empty when ctx ended, as when the worker stops: the caller records that.
func notStarted(ctx context.Context, err error) (resource.TargetState, *resource.TargetResult) {
	switch {
	case errors.Is(err, errCancelledInLine):
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled}
	case errors.Is(err, errDeadlineInLine):
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassOperationDeadlineExceeded}
	case ctx.Err() != nil:
		return "", nil
	}
	return resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassConnectorAtCapacity}
}
