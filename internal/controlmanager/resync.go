package controlmanager

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// periodicResync scans one controller's kind every interval. While another
// replica holds that kind's scan lease it retries every quarter interval, so
// it takes over soon after a crashed holder's lease expires (AUDIT/20
// F20-08).
func (e *Engine) periodicResync(ctx context.Context, r *registration, leaseHeld bool) {
	delay := jitterInterval(e.resyncInterval(r))
	if leaseHeld {
		delay = jitterInterval(e.resyncInterval(r) / 4)
	}
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		err := e.scan(ctx, r)
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, errResyncLeaseHeld) {
			e.deps.Logger.Warn("periodic Control Manager resync failed", "kind", r.controller.Kind(), "error_class", errorClass(err), "error", err)
		}
		delay = jitterInterval(e.resyncInterval(r))
		if errors.Is(err, errResyncLeaseHeld) {
			delay = jitterInterval(e.resyncInterval(r) / 4)
		}
	}
}

// errResyncLeaseHeld: another replica holds the scan lease.
var errResyncLeaseHeld = errors.New("another Control Manager holds the resync lease")

// scan is one resync. A panic in it is an error like others, except that it
// gives the scan lease back: another replica may do better.
func (e *Engine) scan(ctx context.Context, r *registration) error {
	return e.panics.resync.Catch(ctx, func(ctx context.Context) error {
		finished := false
		defer func() { //nolint:contextcheck // the lease is released also when ctx has ended
			if !finished {
				e.releaseResyncLease(r.controller.Kind())
			}
		}()
		err := e.resync(ctx, r)
		finished = true
		return err
	})
}

// resync queues every key the controller lists, under that kind's scan lease.
//
//nolint:gocognit // predates the limit; split when next reworked
func (e *Engine) resync(ctx context.Context, r *registration) error {
	controller := r.controller
	kind := controller.Kind()
	var scanLease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		var err error
		// The scan covers every workspace; a lease row must name an existing
		// one.
		scanLease, acquired, err = e.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: "resync", WorkspaceID: domain.DefaultWorkspaceID, ID: string(kind), Owner: e.ownerID,
		}, e.now(), resyncLeaseTTL(e.resyncInterval(r)))
		if err != nil {
			return err
		}
		if !acquired {
			return errResyncLeaseHeld // another PostgreSQL manager owns the full scan
		}
		e.holdResyncLease(kind, scanLease)
	}
	cursor := ResourceKey{Kind: kind}
	for {
		if e.deps.Leases != nil {
			renewed, ok, err := e.deps.Leases.RenewResourceLease(ctx, scanLease, e.now(), resyncLeaseTTL(e.resyncInterval(r)))
			if err != nil {
				return err
			}
			if !ok {
				return errors.New("resync leadership lease lost")
			}
			scanLease = renewed
			e.holdResyncLease(kind, renewed)
		}
		page, err := controller.List(ctx, cursor, e.cfg.PageSize)
		if err != nil {
			return err
		}
		for _, key := range page {
			key.Kind = kind // a lister queues only its own kind
			cursor = key
			for refused := false; ; refused = true {
				admission := r.queue.Add(key)
				if admission == QueueAccepted || admission == QueueCoalesced {
					break
				}
				if admission == QueueShuttingDown {
					return context.Canceled
				}
				if !refused {
					e.metrics.dropped.WithLabelValues(controller.Name()).Inc()
				}
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-time.After(25 * time.Millisecond):
				}
			}
		}
		if len(page) < e.cfg.PageSize {
			return nil
		}
	}
}

func (e *Engine) holdResyncLease(kind ResourceKind, lease resource.Lease) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.resyncLeases[kind] = lease
}

func (e *Engine) resyncInterval(r *registration) time.Duration {
	if r.cfg.ResyncInterval > 0 {
		return r.cfg.ResyncInterval
	}
	return e.cfg.ResyncInterval
}

// resyncLeaseTTL keeps the scan lease until just after the holder's next
// scan (interval plus a quarter, more than the ±10 % jitter), so scans stay
// one per interval cluster-wide, and a crashed holder blocks the others for
// at most that long. It was twice the interval with a 2-minute floor
// (AUDIT/20 F20-08).
func resyncLeaseTTL(interval time.Duration) time.Duration {
	ttl := interval + interval/4
	if ttl < time.Second {
		ttl = time.Second
	}
	if ttl > time.Hour {
		ttl = time.Hour
	}
	return ttl
}

func (e *Engine) releaseResyncLeases() {
	if e.deps.Leases == nil {
		return
	}
	e.mu.Lock()
	leases := e.resyncLeases
	e.resyncLeases = make(map[ResourceKind]resource.Lease)
	e.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for kind, lease := range leases {
		e.returnResyncLease(ctx, kind, lease)
	}
}

func (e *Engine) releaseResyncLease(kind ResourceKind) {
	e.mu.Lock()
	lease, held := e.resyncLeases[kind]
	delete(e.resyncLeases, kind)
	e.mu.Unlock()
	if held {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		e.returnResyncLease(ctx, kind, lease)
	}
}

func (e *Engine) returnResyncLease(ctx context.Context, kind ResourceKind, lease resource.Lease) {
	if err := e.deps.Leases.ReleaseResourceLease(ctx, lease); err != nil {
		e.deps.Logger.Warn("resync lease release failed", "kind", kind, "error_class", errorClass(err), "error", err)
	}
}
