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
	mu       sync.Mutex
	lag      float64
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
			Help: "Audit anchor attempts that failed (sink or database)."})}
	telemetry.MustRegister(registerer, a.anchors, a.failures, prometheus.NewGaugeFunc(prometheus.GaugeOpts{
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
			a.logger.Error("audit anchor failed", "error", err)
			delay = min(max(delay*2, poll), maxBackoff)
			continue
		}
		delay = poll
	}
}

// Once anchors every workspace whose head needs it and reports the first error.
func (a *Anchorer) Once(ctx context.Context) error {
	heads, err := a.store.AuditHeads(ctx)
	if err != nil {
		a.failures.Inc()
		return fmt.Errorf("read audit heads: %w", err)
	}
	now := a.now()
	var first error
	var lag time.Duration
	for _, head := range heads {
		last, err := a.store.LastAnchor(ctx, head.WorkspaceID)
		if err != nil {
			a.failures.Inc()
			first = errors.Join(first, err)
			continue
		}
		if last != nil && last.EventID == head.EventID && last.Hash == head.Hash {
			continue
		}
		since := time.Duration(0)
		prev := ""
		if last != nil {
			since, prev = now.Sub(last.AnchoredAt), last.AnchorHash
		}
		if last != nil && since < a.interval && last.CheckpointHash == head.CheckpointHash {
			continue // changed, but inside the interval; the lag gauge stays 0 until it is overdue
		}
		record := auditanchor.NewRecord(head.WorkspaceID, head.EventID, head.Hash, head.Events, head.CheckpointHash, prev, now)
		if err := a.sink.Write(ctx, record); err != nil {
			a.failures.Inc()
			first = errors.Join(first, fmt.Errorf("workspace %d: %w", head.WorkspaceID, err))
			lag = max(lag, since)
			continue
		}
		if err := a.store.SaveAnchor(ctx, record, now); err != nil {
			a.failures.Inc()
			first = errors.Join(first, err)
			continue
		}
		a.anchors.Inc()
	}
	a.mu.Lock()
	a.lag = lag.Seconds()
	a.mu.Unlock()
	return first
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
