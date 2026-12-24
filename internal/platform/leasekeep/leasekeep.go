// Package leasekeep renews a lease while the work it protects runs, and ends
// the work before the lease does.
package leasekeep

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// ErrGone is what Renew wraps when the lease cannot be renewed any more: it is
// held elsewhere, or what it protects is over. The work ends at once.
var ErrGone = errors.New("the lease is gone")

var errEnding = errors.New("the lease is about to end and could not be renewed")

// Config says how one lease is kept.
type Config struct {
	// TTL is how long a renewal stores the lease for, from when it was sent.
	TTL time.Duration
	// Every is the time between renewals that work.
	Every time.Duration
	// Renew stores the lease. Its context limits one try.
	Renew func(context.Context) error
	// Failed, when set, hears of a try that will be repeated.
	Failed func(error)
	// Lost, when set, hears why the work was ended.
	Lost func(error)
}

// TryTimeout limits one call to the store under a lease of ttl, so that a
// database that does not answer is treated as one that refuses.
func TryTimeout(ttl time.Duration) time.Duration { return min(10*time.Second, ttl/8) }

// Keeper keeps one lease.
type Keeper struct {
	cfg    Config
	ctx    context.Context
	cancel context.CancelFunc
	// expiry ends the work a margin before the stored lease does, whether or
	// not a renewal has returned by then.
	expiry *time.Timer
	until  atomic.Int64
	lost   atomic.Bool
	stop   chan struct{}
	done   chan struct{}
}

// Start renews the lease stored until the given time. The returned context is
// for the work: it ends with the parent, on Stop, or when the lease cannot be
// kept. The caller must call Stop.
func Start(parent context.Context, cfg Config, until time.Time) (context.Context, *Keeper) {
	k := &Keeper{cfg: cfg, stop: make(chan struct{}), done: make(chan struct{})}
	ctx, cancel := context.WithCancel(parent)
	k.ctx, k.cancel = ctx, cancel
	k.until.Store(until.UnixNano())
	k.expiry = time.AfterFunc(k.workTime(until), func() { k.lose(errEnding) })
	go k.run(ctx)
	return ctx, k
}

// Until is when the last stored lease ends.
func (k *Keeper) Until() time.Time { return time.Unix(0, k.until.Load()) }

// Lost reports whether the work was ended because of the lease.
func (k *Keeper) Lost() bool { return k.lost.Load() }

// Stop ends the renewals and the context.
func (k *Keeper) Stop() {
	close(k.stop)
	<-k.done
	k.expiry.Stop()
	k.cancel()
}

// workTime is how long the work may still go on under a lease stored until
// the given time.
func (k *Keeper) workTime(until time.Time) time.Duration { return time.Until(until) - k.cfg.TTL/8 }

func (k *Keeper) lose(err error) {
	if k.ctx.Err() != nil {
		return
	}
	k.lost.Store(true)
	k.cancel()
	if k.cfg.Lost != nil {
		k.cfg.Lost(err)
	}
}

func (k *Keeper) run(work context.Context) {
	defer close(k.done)
	next := time.NewTimer(k.cfg.Every)
	defer next.Stop()
	retry := min(5*time.Second, k.cfg.TTL/16)
	for {
		select {
		case <-k.stop:
			return
		case <-work.Done():
			return
		case <-next.C:
		}
		sent := time.Now()
		ctx, done := context.WithTimeout(work, TryTimeout(k.cfg.TTL))
		err := k.cfg.Renew(ctx)
		done()
		switch {
		case err == nil:
			// Too late if the work has already been ended.
			if !k.expiry.Stop() {
				return
			}
			until := sent.Add(k.cfg.TTL)
			k.until.Store(until.UnixNano())
			k.expiry.Reset(k.workTime(until))
			next.Reset(k.cfg.Every)
		case errors.Is(err, ErrGone):
			k.lose(err)
			return
		default:
			if work.Err() == nil && k.cfg.Failed != nil {
				k.cfg.Failed(err)
			}
			next.Reset(retry)
		}
	}
}
