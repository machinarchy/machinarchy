// Package job runs audit anchoring in the background: it sends each workspace's
// newest audit hash to the configured sink, and can refuse to prune audit
// events while anchoring is behind.
package job

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	maxPoll    = 30 * time.Second
	maxBackoff = 5 * time.Minute
)

// Anchorer writes a workspace's head to the sink when it changed, at most once
// per interval, and right away after a prune (the checkpoint changed). Sink
// failures never block audited work: they are retried with backoff and shown
// in metrics.
type Anchorer struct {
	store    auditanchor.Store
	sink     auditanchor.Sink
	interval time.Duration
	logger   *slog.Logger
	now      func() time.Time

	anchors  prometheus.Counter
	failures prometheus.Counter
	refused  prometheus.Counter
	panics   *telemetry.JobPanics
	mu       sync.Mutex
	lag      float64
	// failingSince is when the passes began to fail without a clean one since;
	// it keeps the lag growing while the store cannot be read.
	failingSince time.Time
}

// New builds an Anchorer. registerer and logger may be nil.
func New(store auditanchor.Store, sink auditanchor.Sink, interval time.Duration, registerer prometheus.Registerer, logger *slog.Logger) (*Anchorer, error) {
	if store == nil || sink == nil || interval <= 0 {
		return nil, errors.New("audit anchoring needs a store, a sink, and a positive interval")
	}
	if logger == nil {
		logger = slog.Default()
	}
	a := &Anchorer{store: store, sink: sink, interval: interval, logger: logger, now: time.Now,
		anchors: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "audit_anchors_total",
			Help: "Audit anchors acknowledged by the sink."}),
		failures: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "audit_anchor_failures_total",
			Help: "Audit anchor attempts that failed (sink or database)."}),
		refused: prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: "audit_anchor_refused_total",
			Help: "Failed audit anchor attempts that the sink refused for good (4xx except 408 and 429)."}),
		panics: telemetry.NewJobPanics(registerer, logger, "audit-anchor")}
	telemetry.MustRegister(registerer, a.anchors, a.failures, a.refused, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Namespace: "machinarchy", Name: "audit_anchor_lag_seconds",
		Help: "Age of the oldest audit head the sink has not acknowledged (0 when all are anchored)."}, func() float64 {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.lag
	}))
	return a, nil
}

// Start runs until ctx ends.
func (a *Anchorer) Start(ctx context.Context) error {
	poll := min(a.interval, maxPoll)
	delay := time.Duration(0)
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil
		case <-timer.C:
		}
		if err := a.Once(ctx); err != nil && ctx.Err() == nil {
			delay = min(max(delay*2, poll), maxBackoff)
			if errors.Is(err, auditanchor.ErrRefused) {
				delay = maxBackoff
			}
			a.logger.Error("audit anchor failed", "error", err, "retry_in", delay)
			continue
		}
		delay = poll
	}
}

// Once anchors every workspace whose head needs it and reports the first error.
// The lag gauge is the age of the oldest head the sink has not acknowledged:
// counted from the last anchor, or from the oldest event when there never was
// one. A read or save that fails raises it too, so a broken store is not
// shown as healthy.
func (a *Anchorer) Once(ctx context.Context) error {
	now := a.now()
	lag, first := a.pass(ctx, now)
	a.mu.Lock()
	defer a.mu.Unlock()
	if first == nil {
		a.failingSince = time.Time{}
	} else {
		if a.failingSince.IsZero() {
			a.failingSince = now
		}
		lag = max(lag, now.Sub(a.failingSince))
	}
	a.lag = lag.Seconds()
	return first
}

func (a *Anchorer) pass(ctx context.Context, now time.Time) (lag time.Duration, first error) {
	var heads []auditanchor.Head
	err := a.panics.Catch(ctx, func(ctx context.Context) (err error) {
		heads, err = a.store.AuditHeads(ctx)
		return err
	})
	if err != nil {
		a.failures.Inc()
		return 0, fmt.Errorf("read audit heads: %w", err)
	}
	for _, head := range heads {
		// A workspace that fails or panics does not keep the others from their
		// anchors.
		err := a.panics.Catch(ctx, func(ctx context.Context) error {
			behind, err := a.anchor(ctx, head, now)
			lag = max(lag, behind)
			return err
		})
		if err != nil {
			a.failures.Inc()
			if errors.Is(err, auditanchor.ErrRefused) {
				a.refused.Inc()
			}
			first = errors.Join(first, fmt.Errorf("workspace %d: %w", head.WorkspaceID, err))
		}
	}
	return lag, first
}

// anchor writes one workspace's head when it is due. When that fails, behind is
// the age of what the sink has not acknowledged.
func (a *Anchorer) anchor(ctx context.Context, head auditanchor.Head, now time.Time) (behind time.Duration, err error) {
	last, err := a.store.LastAnchor(ctx, head.WorkspaceID)
	if err != nil {
		return 0, err
	}
	if last != nil && last.EventID == head.EventID && last.Hash == head.Hash {
		return 0, nil
	}
	since := time.Duration(0)
	prev := ""
	switch {
	case last != nil:
		since, prev = now.Sub(last.AnchoredAt), last.AnchorHash
	case !head.FirstEventAt.IsZero():
		since = max(0, now.Sub(head.FirstEventAt))
	}
	if last != nil && since < a.interval && last.CheckpointHash == head.CheckpointHash {
		return 0, nil // changed, but inside the interval; the lag gauge stays 0 until it is overdue
	}
	record := auditanchor.NewRecord(head.WorkspaceID, head.EventID, head.Hash, head.Events, head.CheckpointHash, prev, now)
	if err := a.sink.Write(ctx, record); err != nil {
		return since, err
	}
	if err := a.store.SaveAnchor(ctx, record, now); err != nil {
		return since, err
	}
	a.anchors.Inc()
	return 0, nil
}

// Guard refuses audit prunes while anchors are stale (MACHINARCHY_AUDIT_ANCHOR_REQUIRED).
type Guard struct {
	Store    auditanchor.Store
	Interval time.Duration
	Now      func() time.Time
}

var _ domain.AnchorGuard = Guard{}

// CheckAnchorFresh implements domain.AnchorGuard: the newest anchor must be
// younger than twice the interval, unless the head is already anchored.
func (g Guard) CheckAnchorFresh(ctx context.Context, workspaceID domain.WorkspaceID) error {
	now := time.Now
	if g.Now != nil {
		now = g.Now
	}
	heads, err := g.Store.AuditHeads(ctx)
	if err != nil {
		return err
	}
	for _, head := range heads {
		if head.WorkspaceID != workspaceID {
			continue
		}
		last, err := g.Store.LastAnchor(ctx, workspaceID)
		if err != nil {
			return err
		}
		if last != nil && last.EventID == head.EventID && last.Hash == head.Hash {
			return nil
		}
		if last == nil || now().Sub(last.AnchoredAt) > 2*g.Interval {
			return domain.ErrAuditAnchorStale
		}
	}
	return nil
}
