package controlmanager

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	// pruneBatch bounds one delete, so it ends far below the statement limit
	// and holds no lock for long.
	pruneBatch = 500
	// pruneLeaseTTL outlasts a batch by a wide margin; each batch renews it.
	pruneLeaseTTL = 2 * time.Minute
)

// pruneTimes says when old outbox events are deleted.
type pruneTimes struct {
	first time.Duration // after the start
	every time.Duration // after a finished pass
	retry time.Duration // after a failed pass, or while another server prunes
	pause time.Duration // between batches, so other writers get their turn
}

// The first pass is soon after the start, so a server restarted daily still
// cleans up.
var defaultPruneTimes = pruneTimes{first: time.Minute, every: 24 * time.Hour, retry: time.Hour, pause: 50 * time.Millisecond}

// errPruneLeaseHeld: another server deletes old events now.
var errPruneLeaseHeld = errors.New("another Control Manager holds the outbox clean-up lease")

// pruneLoop deletes old outbox events beside the dispatch loop, so events are
// delivered during a long pass.
func (e *Engine) pruneLoop(ctx context.Context, times pruneTimes) {
	delay := times.first
	for {
		if !sleep(ctx, delay) {
			return
		}
		delay = times.every
		var deleted int64
		err := e.panics.prune.Catch(ctx, func(ctx context.Context) (err error) {
			deleted, err = e.pruneOutbox(ctx, times.pause)
			return err
		})
		if deleted > 0 {
			e.deps.Logger.Info("old outbox events deleted", "events", deleted)
		}
		if err != nil && ctx.Err() == nil {
			delay = times.retry
			if !errors.Is(err, errPruneLeaseHeld) {
				e.deps.Logger.Warn("outbox retention pass failed", "error_class", errorClass(err), "error", err)
			}
		}
	}
}

// pruneOutbox runs one pass, batch by batch, until nothing old is left. With
// several servers it holds a lease, so one of them works at a time.
func (e *Engine) pruneOutbox(ctx context.Context, pause time.Duration) (deleted int64, err error) {
	var lease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		lease, acquired, err = e.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: "outbox-prune", WorkspaceID: domain.DefaultWorkspaceID, ID: "outbox", Owner: e.ownerID,
		}, e.now(), pruneLeaseTTL)
		if err != nil {
			return 0, err
		}
		if !acquired {
			return 0, errPruneLeaseHeld
		}
		defer func() {
			releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if releaseErr := e.deps.Leases.ReleaseResourceLease(releaseCtx, lease); releaseErr != nil {
				e.deps.Logger.Warn("release outbox clean-up lease failed; it expires by itself", "error", releaseErr)
			}
		}()
	}
	for {
		n, err := e.deps.Outbox.Prune(ctx, e.now(), pruneBatch)
		deleted += n
		if err != nil || n < pruneBatch {
			return deleted, err
		}
		if !sleep(ctx, pause) {
			return deleted, ctx.Err()
		}
		if e.deps.Leases != nil {
			renewed, ok, err := e.deps.Leases.RenewResourceLease(ctx, lease, e.now(), pruneLeaseTTL)
			if err != nil {
				return deleted, err
			}
			if !ok {
				return deleted, errors.New("outbox clean-up lease lost")
			}
			lease = renewed
		}
	}
}

// sleep waits for d and reports false when ctx ended first.
func sleep(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
