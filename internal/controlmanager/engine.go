// Package controlmanager runs the controllers: background loops that compare
// what should be true with what is recorded and take the next step. There are
// controllers for Hosts, Operations, schedules and keeping Host facts fresh. A
// change wakes its controller, and a periodic rescan catches anything missed,
// so a step must be safe to repeat. Controllers do no remote work: they ask
// probes and dispatchers for it.
//
// See ADR-074.
package controlmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math/rand"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"golang.org/x/time/rate"
)

var (
	ErrDuplicateController = errors.New("a controller is already registered for this resource kind")
	ErrNoControllers       = errors.New("at least one controller must be registered before startup")
)

type ReconcileResult struct{ RequeueAfter time.Duration }

type Controller interface {
	Name() string
	Kind() ResourceKind
	Reconcile(context.Context, ResourceKey) (ReconcileResult, error)
	// List is the resync lister: up to limit keys of this kind in
	// (WorkspaceID, ID) order, after the given key. The zero WorkspaceID and
	// ID start the scan, and a page shorter than limit ends it.
	List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error)
}

// Config holds the engine's settings. Workers, QueueCapacity, the retry
// delays, ReconcileTimeout and the rate limit are the defaults of each
// controller's own queue and workers (see ControllerConfig).
type Config struct {
	Workers             int
	QueueCapacity       int
	RetryBaseDelay      time.Duration
	RetryMaxDelay       time.Duration
	ResyncInterval      time.Duration
	OutboxPollInterval  time.Duration
	OutboxLeaseDuration time.Duration
	ResourceLeaseTTL    time.Duration
	ReconcileTimeout    time.Duration
	ShutdownTimeout     time.Duration
	PageSize            int
	RateLimitPerSecond  rate.Limit
	RateBurst           int
}

func DefaultConfig() Config {
	return Config{Workers: 4, QueueCapacity: 1024, RetryBaseDelay: time.Second, RetryMaxDelay: 5 * time.Minute, ResyncInterval: 5 * time.Minute,
		OutboxPollInterval: 250 * time.Millisecond, OutboxLeaseDuration: 30 * time.Second,
		ResourceLeaseTTL: 2 * time.Minute, ReconcileTimeout: 30 * time.Second,
		ShutdownTimeout: 30 * time.Second, PageSize: 200, RateLimitPerSecond: 20, RateBurst: 20}
}

type Dependencies struct {
	Profiles interface {
		ListHostsByAccessProfile(context.Context, domain.WorkspaceID, resource.ID) ([]resource.HostKey, error)
	}
	Outbox eventing.OutboxStore
	Leases resource.LeaseStore // nil for the SQLite single-manager profile
	Logger *slog.Logger
	// Registerer receives the engine's metrics; nil leaves them unexported.
	Registerer prometheus.Registerer
}

type Engine struct {
	metrics      *engineMetrics
	deps         Dependencies
	cfg          Config
	controllers  map[ResourceKind]*registration
	ownerID      string
	now          func() time.Time // decides lease and outbox expiry
	mu           sync.Mutex
	resyncLeases map[ResourceKind]resource.Lease // scan leases held now
	started      bool
	ready        atomic.Bool
	initialScan  atomic.Bool
}

// registration is one controller with its own queue and rate limit, so one
// kind cannot take another's capacity or workers (ADR-074 §2).
type registration struct {
	controller Controller
	cfg        ControllerConfig
	limiter    *rate.Limiter
	queue      *ResourceQueue // set by Start, under Engine.mu
}

func NewEngine(deps Dependencies, cfg Config) (*Engine, error) {
	if deps.Outbox == nil {
		return nil, errors.New("control manager requires an outbox repository")
	}
	defaults := DefaultConfig()
	if cfg.Workers <= 0 {
		cfg.Workers = defaults.Workers
	}
	if cfg.QueueCapacity <= 0 {
		cfg.QueueCapacity = defaults.QueueCapacity
	}
	if cfg.RetryBaseDelay <= 0 {
		cfg.RetryBaseDelay = defaults.RetryBaseDelay
	}
	if cfg.RetryMaxDelay < cfg.RetryBaseDelay {
		cfg.RetryMaxDelay = defaults.RetryMaxDelay
	}
	if cfg.ResyncInterval <= 0 {
		cfg.ResyncInterval = defaults.ResyncInterval
	}
	if cfg.OutboxPollInterval <= 0 {
		cfg.OutboxPollInterval = defaults.OutboxPollInterval
	}
	if cfg.OutboxLeaseDuration <= 0 {
		cfg.OutboxLeaseDuration = defaults.OutboxLeaseDuration
	}
	if cfg.ResourceLeaseTTL <= 0 {
		cfg.ResourceLeaseTTL = defaults.ResourceLeaseTTL
	}
	if cfg.ReconcileTimeout <= 0 {
		cfg.ReconcileTimeout = defaults.ReconcileTimeout
	}
	if cfg.ShutdownTimeout <= 0 {
		cfg.ShutdownTimeout = defaults.ShutdownTimeout
	}
	if cfg.PageSize <= 0 || cfg.PageSize > 500 {
		cfg.PageSize = defaults.PageSize
	}
	if cfg.RateLimitPerSecond <= 0 {
		cfg.RateLimitPerSecond = defaults.RateLimitPerSecond
	}
	if cfg.RateBurst <= 0 {
		cfg.RateBurst = defaults.RateBurst
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate Control Manager instance ID: %w", err)
	}
	engine := &Engine{deps: deps, cfg: cfg, controllers: make(map[ResourceKind]*registration), resyncLeases: make(map[ResourceKind]resource.Lease), ownerID: string(id), now: time.Now}
	engine.metrics = newEngineMetrics(deps.Registerer, engine.queueDepths)
	return engine, nil
}

func (e *Engine) queueDepths() map[string]int {
	e.mu.Lock()
	defer e.mu.Unlock()
	depths := make(map[string]int, len(e.controllers))
	for _, r := range e.controllers {
		depth := 0
		if r.queue != nil {
			depth = r.queue.Len()
		}
		depths[r.controller.Name()] = depth
	}
	return depths
}

// Register adds a controller with its own queue, workers, rate limit and step
// timeout. Without settings, or for a zero field, the engine's Config applies.
// A value outside its range is refused (ErrInvalidControllerConfig).
func (e *Engine) Register(controller Controller, settings ...ControllerConfig) error {
	if e == nil || controller == nil || controller.Kind() == "" || controller.Name() == "" || len(settings) > 1 {
		return errors.New("valid controller is required")
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.started {
		return errors.New("controllers cannot be registered after startup")
	}
	if _, ok := e.controllers[controller.Kind()]; ok {
		return ErrDuplicateController
	}
	var cfg ControllerConfig
	if len(settings) == 1 {
		cfg = settings[0]
	}
	cfg = cfg.withDefaults(e.cfg)
	if err := cfg.validate(); err != nil {
		return fmt.Errorf("controller %s: %w", controller.Name(), err)
	}
	workers := cfg.Workers
	for _, other := range e.controllers {
		if other.controller.Name() == controller.Name() {
			return ErrDuplicateController // the name labels its metrics
		}
		workers += other.cfg.Workers
	}
	if workers > MaxTotalWorkers {
		return fmt.Errorf("%w: all controllers together have %d workers, allowed %d", ErrInvalidControllerConfig, workers, MaxTotalWorkers)
	}
	e.controllers[controller.Kind()] = &registration{controller: controller, cfg: cfg,
		limiter: rate.NewLimiter(cfg.RateLimitPerSecond, cfg.RateBurst)}
	e.metrics.queueWait.WithLabelValues(controller.Name())
	e.metrics.dropped.WithLabelValues(controller.Name())
	return nil
}

func (e *Engine) ReadinessName() string { return "control-manager" }
func (e *Engine) CheckReadiness(ctx context.Context) error {
	if ctx == nil {
		return errors.New("readiness context is required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if e == nil || !e.ready.Load() || !e.initialScan.Load() {
		return errors.New("control manager recovery scan is incomplete")
	}
	return nil
}

// Start owns the bounded dispatcher, scanner, and worker lifecycles until ctx
// is canceled. Shutdown stops admissions first and drains queued/current work
// up to ShutdownTimeout, then cancels remaining reconcile contexts.
func (e *Engine) Start(ctx context.Context) error { //nolint:contextcheck // work drains after ctx is cancelled
	if e == nil || ctx == nil {
		return errors.New("control manager and context are required")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// instance_id is this engine's owner_id in resource_leases and the outbox.
	e.deps.Logger.Info("control manager engine started", "instance_id", e.ownerID)
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return errors.New("control manager already started")
	}
	if len(e.controllers) == 0 {
		e.mu.Unlock()
		return ErrNoControllers
	}
	e.started = true
	for _, r := range e.controllers {
		r.queue = NewResourceQueue(r.cfg.QueueCapacity, r.cfg.RetryBaseDelay, r.cfg.RetryMaxDelay)
	}
	e.mu.Unlock()

	admissionCtx, stopAdmission := context.WithCancel(ctx)
	// Not derived from ctx, so running work can drain after admission stops; cancelWork ends it.
	workCtx, cancelWork := context.WithCancel(context.Background())
	var background sync.WaitGroup
	var workers sync.WaitGroup
	// Registration is closed, so the map is read without the lock from here.
	for _, r := range e.controllers {
		for i := 0; i < r.cfg.Workers; i++ {
			workers.Add(1)
			go func() { defer workers.Done(); e.worker(workCtx, r) }()
		}
	}
	background.Add(1)
	go func() { defer background.Done(); e.dispatchLoop(admissionCtx) }()

	// Each controller is scanned on its own goroutine, so a long or blocked
	// scan of one kind does not hold back another's.
	scanned := make(chan error, len(e.controllers))
	for _, r := range e.controllers {
		background.Add(1)
		go func() {
			defer background.Done()
			err := e.resync(admissionCtx, r)
			held := errors.Is(err, errResyncLeaseHeld)
			if err != nil && !held {
				scanned <- fmt.Errorf("startup resync of %s: %w", r.controller.Kind(), err)
				return
			}
			scanned <- nil
			e.periodicResync(admissionCtx, r, held)
		}()
	}
	for range e.controllers {
		if err := <-scanned; err != nil {
			e.deps.Logger.Error("Control Manager startup resync failed", "error_class", errorClass(err), "error", err)
			stopAdmission()
			e.shutdownQueues()
			cancelWork()
			workers.Wait()
			background.Wait()
			e.releaseResyncLeases() //nolint:contextcheck // leases are released after ctx is cancelled
			return err
		}
	}
	e.initialScan.Store(true)
	e.ready.Store(true)
	<-ctx.Done()
	e.ready.Store(false)
	stopAdmission()
	e.shutdownQueues()
	background.Wait()

	finished := make(chan struct{})
	go func() { workers.Wait(); close(finished) }()
	drain := e.cfg.ShutdownTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < drain {
			drain = remaining
		}
	}
	timer := time.NewTimer(drain)
	defer timer.Stop()
	select {
	case <-finished:
	case <-timer.C:
		e.deps.Logger.Warn("Control Manager drain deadline reached; canceling active reconciliations")
		cancelWork()
		select {
		case <-finished:
		case <-time.After(2 * time.Second):
			e.deps.Logger.Error("Control Manager workers did not stop after cancellation")
		}
	}
	cancelWork()
	e.releaseResyncLeases() //nolint:contextcheck // leases are released after ctx is cancelled
	return nil
}

func (e *Engine) shutdownQueues() {
	for _, r := range e.controllers {
		r.queue.Shutdown()
	}
}

// Wake queues one key of a registered controller at once, for a caller in
// this process that changed what a step reads. Before Start it does nothing:
// the startup resync finds the key.
func (e *Engine) Wake(key ResourceKey) {
	e.mu.Lock()
	var queue *ResourceQueue
	if r := e.controllers[key.Kind]; r != nil {
		queue = r.queue
	}
	e.mu.Unlock()
	if queue != nil {
		queue.Add(key) // a full queue drops it: the resync finds it again
	}
}

// eventAware is a controller that treats a key queued by an event differently
// from one found by the resync.
type eventAware interface{ Requested(ResourceKey) }

// enqueue offers key to its controller's queue. A key of an unregistered kind
// has nothing to run and counts as accepted.
func (e *Engine) enqueue(key ResourceKey) Admission {
	r := e.controllers[key.Kind]
	if r == nil {
		return QueueAccepted
	}
	// Told before the key is queued, so the step it leads to sees it.
	if aware, ok := r.controller.(eventAware); ok {
		aware.Requested(key)
	}
	admission := r.queue.Add(key)
	if admission == QueueBackpressured {
		e.metrics.dropped.WithLabelValues(r.controller.Name()).Inc()
	}
	return admission
}

func (e *Engine) dispatchLoop(ctx context.Context) {
	ticker := time.NewTicker(e.cfg.OutboxPollInterval)
	defer ticker.Stop()
	// The first pass is soon after the start, so a server restarted daily
	// still cleans up; later passes run once a day.
	nextPrune := e.now().Add(time.Minute)
	for {
		if err := e.dispatchBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			e.deps.Logger.Warn("outbox dispatch failed", "error_class", errorClass(err), "error", err)
		}
		if e.now().After(nextPrune) {
			if _, err := e.deps.Outbox.Prune(ctx, e.now()); err != nil {
				e.deps.Logger.Warn("outbox retention pass failed", "error_class", errorClass(err), "error", err)
			}
			nextPrune = e.now().Add(24 * time.Hour)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// stopReleaseTimeout bounds handing claimed deliveries back when the
// dispatcher stops (AUDIT Q-18); a delivery not released in time is reclaimed
// after its lease expires.
var stopReleaseTimeout = 2 * time.Second

//nolint:gocognit // predates the limit; split when next reworked
func (e *Engine) dispatchBatch(ctx context.Context) error {
	claimed, err := e.deps.Outbox.Claim(ctx, eventing.ConsumerControlManager, e.ownerID, e.now().UTC(), e.cfg.OutboxLeaseDuration, 32)
	if err != nil {
		return err
	}
	e.metrics.deliveries.WithLabelValues("claimed").Add(float64(len(claimed)))
	// Claims are handed back on stop with one shared, bounded context: not
	// the cancelled ctx (the release would fail at once) and not an unbounded
	// one (a hung database would block shutdown). AUDIT Q-18.
	releaseCtx, cancelRelease := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRelease()
	var releaseDeadline sync.Once
	release := func(id resource.ID) error {
		// The bound starts at the first release, not when the batch began.
		releaseDeadline.Do(func() { time.AfterFunc(stopReleaseTimeout, cancelRelease) })
		return e.deps.Outbox.Retry(releaseCtx, eventing.ConsumerControlManager, e.ownerID, id, e.now().Add(time.Second), "dispatcher_stopping")
	}
	for _, delivery := range claimed {
		if err := ctx.Err(); err != nil {
			if releaseErr := release(delivery.Envelope.ID); releaseErr != nil {
				e.deps.Logger.Warn("release outbox delivery on stop failed; it is reclaimed after its lease", "event_id", delivery.Envelope.ID, "error", releaseErr)
			}
			continue
		}
		envelope := delivery.Envelope
		if err := envelope.Validate(); err != nil {
			if quarantineErr := e.deps.Outbox.Quarantine(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now(), "unsupported_or_invalid_event"); quarantineErr != nil {
				return quarantineErr
			}
			e.metrics.deliveries.WithLabelValues("quarantined").Inc()
			continue
		}
		if envelope.Type == eventing.AccessProfileChanged {
			if e.deps.Profiles == nil {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now().Add(outboxRetryDelay(delivery.Attempt)), "profile_repository_unavailable"); retryErr != nil {
					return retryErr
				}
				continue
			}
			profileID := envelope.Subject.ID
			hosts, listErr := e.deps.Profiles.ListHostsByAccessProfile(ctx, envelope.WorkspaceID, profileID)
			if listErr != nil {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now().Add(outboxRetryDelay(delivery.Attempt)), "profile_host_lookup_failed"); retryErr != nil {
					return retryErr
				}
				continue
			}
			backpressured := false
			for _, host := range hosts {
				admission := e.enqueue(ResourceKey{Kind: HostResourceKind, WorkspaceID: host.WorkspaceID, ID: string(host.ID)})
				if admission == QueueBackpressured || admission == QueueShuttingDown {
					backpressured = true
					break
				}
			}
			if backpressured {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now().Add(outboxRetryDelay(delivery.Attempt)), "profile_fanout_backpressured"); retryErr != nil {
					return retryErr
				}
				continue
			}
			if err := e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now()); err != nil {
				return err
			}
			continue
		}
		key := ResourceKey{Kind: ResourceKind(envelope.Subject.Kind), WorkspaceID: envelope.WorkspaceID, ID: string(envelope.Subject.ID)}
		if envelope.Type == eventing.OperationFinished {
			// A finished Operation wakes its owner (ADR-074 §3). Without an
			// owner, or a controller for it, there is nothing to wake.
			var finished eventing.OperationFinish
			if err := json.Unmarshal(envelope.Data, &finished); err != nil {
				return fmt.Errorf("decode finished Operation event: %w", err)
			}
			key.Kind, key.ID = ResourceKind(finished.OwnerKind), finished.OwnerID
			if _, ok := e.controllers[key.Kind]; !ok {
				if err := e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now()); err != nil {
					return err
				}
				continue
			}
		}
		if _, ok := e.controllers[key.Kind]; !ok {
			if quarantineErr := e.deps.Outbox.Quarantine(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now(), "no_registered_controller"); quarantineErr != nil {
				return quarantineErr
			}
			continue
		}
		admission := e.enqueue(key)
		switch admission {
		case QueueAccepted, QueueCoalesced:
			if err := e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now()); err != nil {
				return err
			}
		case QueueBackpressured:
			if err := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, e.now().Add(outboxRetryDelay(delivery.Attempt)), "queue_backpressured"); err != nil {
				return err
			}
		case QueueShuttingDown:
			if err := release(envelope.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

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
		err := e.resync(ctx, r)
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
		if err := e.deps.Leases.ReleaseResourceLease(ctx, lease); err != nil {
			e.deps.Logger.Warn("resync lease release failed", "kind", kind, "error_class", errorClass(err), "error", err)
		}
	}
}

func (e *Engine) worker(ctx context.Context, r *registration) {
	controller, queue := r.controller, r.queue
	for {
		key, since, ok := queue.get(ctx)
		if !ok {
			return
		}
		var started time.Time
		result, err := e.reconcile(ctx, r, key, func() {
			started = time.Now()
			e.metrics.queueWait.WithLabelValues(controller.Name()).Observe(started.Sub(since).Seconds())
		})
		if !started.IsZero() {
			e.metrics.duration.WithLabelValues(controller.Name()).Observe(time.Since(started).Seconds())
		}
		if err != nil {
			e.deps.Logger.Warn("resource reconciliation failed", "controller", controller.Name(), "error_class", errorClass(err), "error", err)
			if !isPermanent(err) {
				e.metrics.reconciles.WithLabelValues(controller.Name(), "retry").Inc()
				_ = queue.AddRateLimited(key)
			} else {
				e.metrics.reconciles.WithLabelValues(controller.Name(), "permanent_error").Inc()
				queue.Forget(key)
			}
		} else {
			e.metrics.reconciles.WithLabelValues(controller.Name(), "success").Inc()
			queue.Forget(key)
			if result.RequeueAfter > 0 {
				_ = queue.AddAfter(key, result.RequeueAfter)
			}
		}
		queue.Done(key)
	}
}

// reconcile runs one step. onStart is called once the rate limit admits it.
func (e *Engine) reconcile(parent context.Context, r *registration, key ResourceKey, onStart func()) (result ReconcileResult, retErr error) {
	controller := r.controller
	ctx, cancel := context.WithTimeout(parent, r.cfg.StepTimeout)
	defer cancel()
	if err := r.limiter.Wait(ctx); err != nil {
		return result, err
	}
	onStart()
	var lease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		lease, acquired, retErr = e.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: string(key.Kind), WorkspaceID: key.WorkspaceID, ID: key.ID, Owner: e.ownerID,
		}, e.now(), e.cfg.ResourceLeaseTTL)
		if retErr != nil {
			return result, retErr
		}
		if !acquired {
			_ = r.queue.AddAfter(key, time.Second)
			return result, nil
		}
		ctx = resource.WithLeaseFence(ctx, resource.LeaseFence{Kind: lease.Kind, WorkspaceID: lease.WorkspaceID, ID: lease.ID, Token: lease.Token})
		leaseCtx, stopLease := context.WithCancel(ctx)
		ctx = leaseCtx
		lost := make(chan struct{})
		var renewer sync.WaitGroup
		renewer.Add(1)
		go func() {
			defer renewer.Done()
			ticker := time.NewTicker(e.cfg.ResourceLeaseTTL / 3)
			defer ticker.Stop()
			for {
				select {
				case <-leaseCtx.Done():
					return
				case <-ticker.C:
					_, ok, err := e.deps.Leases.RenewResourceLease(leaseCtx, lease, e.now(), e.cfg.ResourceLeaseTTL)
					if err != nil || !ok {
						close(lost)
						stopLease()
						return
					}
				}
			}
		}()
		defer func() { //nolint:contextcheck // the lease is released after ctx is cancelled
			stopLease()
			renewer.Wait()
			releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := e.deps.Leases.ReleaseResourceLease(releaseCtx, lease); err != nil && !errors.Is(err, context.Canceled) {
				e.deps.Logger.Warn("resource lease release failed", "error_class", errorClass(err), "error", err)
			}
			releaseCancel()
			select {
			case <-lost:
				retErr = errors.Join(retErr, errors.New("resource lease lost"))
			default:
			}
		}()
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			// The cause and the stack go to the log; the retry path only
			// sees a generic error.
			e.deps.Logger.Error("controller panicked", "controller", controller.Name(), "kind", key.Kind,
				"workspace_id", key.WorkspaceID, "resource_id", key.ID, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
			retErr = errors.New("controller panic")
		}
	}()
	return controller.Reconcile(ctx, key)
}

func outboxRetryDelay(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := time.Second
	for i := 1; i < attempt && delay < 5*time.Minute; i++ {
		delay *= 2
	}
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	delay = time.Duration(float64(delay) * (0.8 + rand.Float64()*0.4)) // #nosec G404 -- non-security retry jitter
	if delay > 5*time.Minute {
		delay = 5 * time.Minute
	}
	return delay
}

func jitterInterval(interval time.Duration) time.Duration {
	return time.Duration(float64(interval) * (0.9 + rand.Float64()*0.2)) // #nosec G404 -- non-security retry jitter
}

type permanentError struct{ error }

func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err}
}
func isPermanent(err error) bool { var target permanentError; return errors.As(err, &target) }
func errorClass(err error) string {
	if err == nil {
		return "none"
	}
	if isPermanent(err) {
		return "permanent"
	}
	return "transient"
}
