package core

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/leasekeep"
)

const (
	// answerWithin is how long a target that has not started waits for the
	// database: a restart or a failover takes seconds, and the target's lease
	// lasts longer.
	answerWithin     = time.Minute
	answerFirstDelay = 100 * time.Millisecond
	answerMaxDelay   = 2 * time.Second
)

// Why a target was not started.
var (
	ErrCancelledBeforeStart = errors.New("cancelled before the target started")
	ErrDeadlineBeforeStart  = errors.New("the Operation deadline passed before the target started")
)

// UntilAnswered calls try, and calls it again for a bounded time while it fails
// with resource.ErrNoAnswer. Everything else is returned at once, so try may
// send a command as long as it returns ErrNoAnswer only when it sent none.
//
// ctx is the target's lease: when it ends, by a stop or a lost lease, try is
// not called again. A cancel and the Operation's deadline end the wait with
// ErrCancelledBeforeStart and ErrDeadlineBeforeStart.
func (s *Sink) UntilAnswered(ctx context.Context, key resource.OperationKey, deadline *time.Time, try func() error) error {
	err := try()
	if !errors.Is(err, resource.ErrNoAnswer) {
		return err
	}
	s.Logger.Warn("the database did not answer; the target waits to start", "operation_id", key.ID, "error", err)
	giveUp := time.Now().Add(answerWithin)
	for delay := answerFirstDelay; ; delay = min(2*delay, answerMaxDelay) {
		wait := delay
		if deadline != nil {
			wait = min(wait, time.Until(*deadline))
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		switch {
		case ctx.Err() != nil:
			return err
		case deadline != nil && !time.Now().Before(*deadline):
			return ErrDeadlineBeforeStart
		case !time.Now().Before(giveUp):
			return err
		}
		// Asked first: a cancel stored during the outage must be seen before
		// anything starts.
		state, stateErr := s.operationState(ctx, key)
		switch {
		case errors.Is(stateErr, resource.ErrNoAnswer):
			continue
		case stateErr != nil:
			return stateErr
		case state == resource.OperationCancelRequested:
			return ErrCancelledBeforeStart
		case ctx.Err() != nil:
			return err
		}
		if err = try(); !errors.Is(err, resource.ErrNoAnswer) {
			return err
		}
	}
}

// ReadUntilAnswered is UntilAnswered for reads of the resource store. The reads
// run under ctx, the wait between them under lease. One read that hangs does
// not use up the wait.
func (s *Sink) ReadUntilAnswered(ctx, lease context.Context, key resource.OperationKey, deadline *time.Time, read func(context.Context) error) error {
	return s.UntilAnswered(lease, key, deadline, func() error {
		readCtx, done := s.tryContext(ctx)
		defer done()
		return resource.NoAnswer(read(readCtx))
	})
}

func (s *Sink) operationState(ctx context.Context, key resource.OperationKey) (resource.OperationState, error) {
	readCtx, done := s.tryContext(ctx)
	defer done()
	state, err := s.Operations.GetOperationState(readCtx, key.WorkspaceID, key.ID)
	return state, resource.NoAnswer(err)
}

// tryContext limits one call to the store when the lease is known.
func (s *Sink) tryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if limit := leasekeep.TryTimeout(s.LeaseTTL); limit > 0 {
		return context.WithTimeout(ctx, limit)
	}
	return context.WithCancel(ctx)
}
