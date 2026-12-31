// Package probe runs Host checks outside the Host controller (ADR-074 §4):
// a bounded number at a time, at most one per Host queued or running, new and
// changed Hosts first. Probes are internal jobs, not audited Operations.
package probe

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
	"github.com/prometheus/client_golang/prometheus"
)

// Checker checks one Host over the network and changes nothing on it.
type Checker interface {
	ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error)
}

// HostReader reads the Host a probe is about to check.
type HostReader interface {
	GetHost(context.Context, domain.WorkspaceID, resource.ID) (*resource.Host, error)
}

const (
	// DefaultCapacity bounds the Hosts waiting for a probe.
	DefaultCapacity = 1024
	defaultTimeout  = 30 * time.Second
	storeTimeout    = 10 * time.Second
	leaseTTL        = 30 * time.Second
	leaseRetry      = 100 * time.Millisecond
	defaultDrain    = 5 * time.Second
)

// Dependencies are what a Prober works with.
type Dependencies struct {
	Hosts   HostReader
	Checker Checker
	// Leases fence the result write between replicas; nil for one process.
	Leases resource.LeaseStore
	// Slots bounds concurrent probes (default domain.DefaultProbeSlots).
	Slots int
	// Capacity bounds the queue (default DefaultCapacity).
	Capacity int
	// Timeout bounds one check (default 30 seconds).
	Timeout time.Duration
	// DrainTimeout bounds finishing the waiting and running checks once the
	// prober is told to stop (default 5 seconds).
	DrainTimeout time.Duration
	Metrics      *slots.Metrics
	// Registerer receives the panics counter; nil leaves it unexported.
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// again is whether a running Host was asked for meanwhile, and how.
type again int

const (
	notAgain again = iota
	againRoutine
	againUrgent
)

type queued struct {
	urgent bool
	since  time.Time
}

// Prober implements resource.Prober.
type Prober struct {
	deps   Dependencies
	panics *telemetry.JobPanics
	sink   resource.ProbeSink
	owner  string
	now    func() time.Time // dates the Host lease

	mu sync.Mutex
	// urgent and routine are the waiting Hosts in arrival order; a key that
	// became urgent stays in routine too and is skipped there.
	urgent, routine []resource.HostKey
	waiting         map[resource.HostKey]queued
	// running holds the Hosts being probed.
	running map[resource.HostKey]again
	signal  chan struct{}
}

// New builds a prober. SetSink must be called before Start.
func New(deps Dependencies) (*Prober, error) {
	if deps.Hosts == nil || deps.Checker == nil {
		return nil, errors.New("prober requires Host storage and a checker")
	}
	if deps.Slots == 0 {
		deps.Slots = domain.DefaultProbeSlots
	}
	if err := slots.Check(slots.Probe, deps.Slots); err != nil {
		return nil, fmt.Errorf("prober: %w", err)
	}
	if deps.Capacity <= 0 {
		deps.Capacity = DefaultCapacity
	}
	if deps.Timeout <= 0 {
		deps.Timeout = defaultTimeout
	}
	if deps.DrainTimeout <= 0 {
		deps.DrainTimeout = defaultDrain
	}
	if deps.Metrics == nil {
		deps.Metrics = slots.NewMetrics(nil)
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate prober identity: %w", err)
	}
	return &Prober{deps: deps, panics: telemetry.NewJobPanics(deps.Registerer, deps.Logger, "host-probe"), owner: string(id), now: time.Now, waiting: map[resource.HostKey]queued{},
		running: map[resource.HostKey]again{}, signal: make(chan struct{}, 1)}, nil
}

// SetSink sets where results go.
func (p *Prober) SetSink(sink resource.ProbeSink) { p.sink = sink }

// RequestProbe implements resource.Prober.
func (p *Prober) RequestProbe(request resource.ProbeRequest) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.add(request.Key, request.Urgent)
}

// add queues a Host; p.mu is held.
func (p *Prober) add(key resource.HostKey, urgent bool) bool {
	if asked, ok := p.running[key]; ok {
		// What it reads may predate this request: probe once more after.
		next := againRoutine
		if urgent {
			next = againUrgent
		}
		p.running[key] = max(asked, next)
		return true
	}
	entry, ok := p.waiting[key]
	switch {
	case ok && (entry.urgent || !urgent):
		return true
	case ok:
		entry.urgent = true
		p.urgent = append(p.urgent, key)
	case len(p.waiting) >= p.deps.Capacity:
		p.deps.Metrics.Refused(slots.Probe)
		return false
	case urgent:
		entry = queued{urgent: true, since: time.Now()}
		p.urgent = append(p.urgent, key)
	default:
		entry = queued{since: time.Now()}
		p.routine = append(p.routine, key)
	}
	p.waiting[key] = entry
	p.wakeWorker()
	return true
}

func (p *Prober) wakeWorker() {
	select {
	case p.signal <- struct{}{}:
	default:
	}
}

// next takes the next Host, urgent ones first.
func (p *Prober) next() (resource.HostKey, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, queue := range []*[]resource.HostKey{&p.urgent, &p.routine} {
		for len(*queue) > 0 {
			key := (*queue)[0]
			*queue = (*queue)[1:]
			entry, ok := p.waiting[key]
			if !ok || entry.urgent != (queue == &p.urgent) {
				continue // taken already, or promoted
			}
			delete(p.waiting, key)
			p.running[key] = notAgain
			p.deps.Metrics.InUse(slots.Probe, len(p.running))
			p.deps.Metrics.Waited(slots.Probe, time.Since(entry.since))
			if len(p.waiting) > 0 {
				p.wakeWorker()
			}
			return key, true
		}
	}
	return resource.HostKey{}, false
}

func (p *Prober) done(key resource.HostKey) {
	p.mu.Lock()
	defer p.mu.Unlock()
	asked := p.running[key]
	delete(p.running, key)
	p.deps.Metrics.InUse(slots.Probe, len(p.running))
	if asked != notAgain {
		p.add(key, asked == againUrgent)
	}
}

// Start probes until ctx ends, then finishes what is already queued or running,
// for at most DrainTimeout. The events that asked for those checks are already
// acknowledged, so a check dropped here waits for the next resync.
func (p *Prober) Start(ctx context.Context) error { //nolint:contextcheck // checks drain after ctx is cancelled
	if p == nil || ctx == nil || p.sink == nil {
		return errors.New("prober, its sink and a context are required")
	}
	p.deps.Logger.Info("prober started", "owner_id", p.owner, "probe_slots", p.deps.Slots)
	// Not derived from ctx, so queued checks can drain; cancelWork ends them.
	workCtx, cancelWork := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelWork()
	var wg sync.WaitGroup
	for range p.deps.Slots {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for workCtx.Err() == nil {
				if key, ok := p.next(); ok {
					p.run(workCtx, key)
					continue
				}
				if ctx.Err() != nil {
					return
				}
				select {
				case <-ctx.Done():
				case <-p.signal:
				}
			}
		}()
	}
	<-ctx.Done()
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(p.deps.DrainTimeout):
		p.deps.Logger.Warn("prober drain deadline reached; canceling Host checks")
		cancelWork()
		<-finished
	}
	return nil
}

// run probes one Host. A check cut off by a stop reports nothing.
func (p *Prober) run(ctx context.Context, key resource.HostKey) {
	defer p.done(key)
	defer func() {
		if recovered := recover(); recovered != nil {
			p.panics.Report(recovered, "host_id", key.ID)
		}
	}()
	checkCtx, cancel := context.WithTimeout(ctx, p.deps.Timeout)
	defer cancel()
	host, err := p.deps.Hosts.GetHost(checkCtx, key.WorkspaceID, key.ID)
	if errors.Is(err, resource.ErrHostNotFound) {
		return
	}
	if err != nil {
		p.warn(ctx, "read Host for a probe failed", key, err)
		return
	}
	if host.Spec.Presence == resource.PresenceAbsent {
		return
	}
	observation, err := p.deps.Checker.ReconcileHost(checkCtx, host)
	if ctx.Err() != nil {
		return
	}
	if err != nil {
		p.warn(ctx, "Host probe failed", key, err)
		return
	}
	if err := p.store(ctx, host, observation); err != nil {
		p.warn(ctx, "store Host probe result failed", key, err)
	}
}

func (p *Prober) warn(ctx context.Context, message string, key resource.HostKey, err error) {
	if ctx.Err() == nil {
		p.deps.Logger.Warn(message, "host_id", key.ID, "error", err)
	}
}

// store hands the result to the sink, under the Host's lease where leases are
// used, so it never overlaps a controller step of the same Host.
func (p *Prober) store(ctx context.Context, host *resource.Host, observation resource.HostObservation) error {
	ctx, cancel := context.WithTimeout(ctx, storeTimeout)
	defer cancel()
	if p.deps.Leases == nil {
		return p.sink.ProbeFinished(ctx, host, observation)
	}
	for {
		lease, acquired, err := p.deps.Leases.AcquireResourceLease(ctx, resource.Lease{Kind: "host",
			WorkspaceID: host.Metadata.WorkspaceID, ID: string(host.Metadata.ID), Owner: p.owner}, p.now(), leaseTTL)
		if err != nil {
			return err
		}
		if acquired {
			defer func() {
				releaseCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer done()
				if err := p.deps.Leases.ReleaseResourceLease(releaseCtx, lease); err != nil {
					p.deps.Logger.Warn("release Host probe lease failed", "host_id", host.Metadata.ID, "error", err)
				}
			}()
			return p.sink.ProbeFinished(resource.WithLeaseFence(ctx, lease.Fence()), host, observation)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(leaseRetry):
		}
	}
}
