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
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"golang.org/x/time/rate"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/platform/leasekeep"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

var (
	ErrDuplicateController = errors.New("a controller is already registered for this resource kind")
	ErrNoControllers       = errors.New("at least one controller must be registered before startup")
	// ErrWorkersRunning is Start's answer when a worker ignored its
	// cancellation. It may still use the database, so do not close it.
	ErrWorkersRunning = errors.New("control manager workers did not stop after cancellation")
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
	panics       enginePanics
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
	agentWatch   *AgentLeaseWatch // nil: no agents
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
	engine.panics = newEnginePanics(deps.Registerer, deps.Logger)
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
// up to ShutdownTimeout, then cancels remaining reconcile contexts. A worker
// that ignores this is reported with ErrWorkersRunning.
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
	background.Add(2)
	go func() { defer background.Done(); e.dispatchLoop(admissionCtx) }()
	if e.agentWatch != nil {
		background.Add(1)
		go func() { defer background.Done(); e.agentLeaseLoop(admissionCtx) }()
	}
	go func() { defer background.Done(); e.pruneLoop(admissionCtx, defaultPruneTimes) }()

	// Each controller is scanned on its own goroutine, so a long or blocked
	// scan of one kind does not hold back another's.
	scanned := make(chan error, len(e.controllers))
	for _, r := range e.controllers {
		background.Add(1)
		go func() {
			defer background.Done()
			err := e.scan(admissionCtx, r)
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
			if !e.stoppedInTime(waited(&workers, &background)) {
				err = errors.Join(err, ErrWorkersRunning)
			}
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

	finished := waited(&workers)
	drain := e.cfg.ShutdownTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if remaining := time.Until(deadline); remaining > 0 && remaining < drain {
			drain = remaining
		}
	}
	timer := time.NewTimer(drain)
	defer timer.Stop()
	var stopErr error
	select {
	case <-finished:
	case <-timer.C:
		e.deps.Logger.Warn("Control Manager drain deadline reached; canceling active reconciliations")
		cancelWork()
		if !e.stoppedInTime(finished) {
			stopErr = ErrWorkersRunning
		}
	}
	cancelWork()
	e.releaseResyncLeases() //nolint:contextcheck // leases are released after ctx is cancelled
	return stopErr
}

// waited is closed when every group is done.
func waited(groups ...*sync.WaitGroup) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		for _, group := range groups {
			group.Wait()
		}
	}()
	return done
}

// stoppedInTime gives cancelled work a short time to end.
func (e *Engine) stoppedInTime(finished <-chan struct{}) bool {
	select {
	case <-finished:
		return true
	case <-time.After(2 * time.Second):
		e.deps.Logger.Error("Control Manager workers did not stop after cancellation")
		return false
	}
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
	for {
		if err := e.panics.dispatch.Catch(ctx, e.dispatchBatch); err != nil && !errors.Is(err, context.Canceled) {
			e.deps.Logger.Warn("outbox dispatch failed", "error_class", errorClass(err), "error", err)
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
		err := e.panics.dispatch.Catch(ctx, func(ctx context.Context) error { return e.deliver(ctx, delivery, release) })
		if errors.Is(err, telemetry.ErrPanicked) {
			// Given back with a delay, as after a failure. Those behind it go on.
			e.deps.Logger.Warn("outbox event given back after a panic", "event_id", delivery.Envelope.ID, "attempt", delivery.Attempt)
			err = e.retryLater(ctx, delivery, "dispatcher_panicked")
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// deliver queues what one event is about and settles the event.
func (e *Engine) deliver(ctx context.Context, delivery eventing.ClaimedEvent, release func(resource.ID) error) error {
	envelope := delivery.Envelope
	if err := envelope.Validate(); err != nil {
		if err := e.quarantine(ctx, envelope.ID, "unsupported_or_invalid_event"); err != nil {
			return err
		}
		e.metrics.deliveries.WithLabelValues("quarantined").Inc()
		return nil
	}
	if envelope.Type == eventing.AccessProfileChanged {
		return e.deliverProfileChange(ctx, delivery)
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
			return e.acknowledge(ctx, envelope.ID)
		}
	}
	if _, ok := e.controllers[key.Kind]; !ok {
		return e.quarantine(ctx, envelope.ID, "no_registered_controller")
	}
	switch e.enqueue(key) {
	case QueueAccepted, QueueCoalesced:
		return e.acknowledge(ctx, envelope.ID)
	case QueueBackpressured:
		return e.retryLater(ctx, delivery, "queue_backpressured")
	case QueueShuttingDown:
		return release(envelope.ID)
	}
	return nil
}

// deliverProfileChange queues every Host that uses the changed Access Profile.
func (e *Engine) deliverProfileChange(ctx context.Context, delivery eventing.ClaimedEvent) error {
	envelope := delivery.Envelope
	if e.deps.Profiles == nil {
		return e.retryLater(ctx, delivery, "profile_repository_unavailable")
	}
	hosts, err := e.deps.Profiles.ListHostsByAccessProfile(ctx, envelope.WorkspaceID, envelope.Subject.ID)
	if err != nil {
		return e.retryLater(ctx, delivery, "profile_host_lookup_failed")
	}
	for _, host := range hosts {
		admission := e.enqueue(ResourceKey{Kind: HostResourceKind, WorkspaceID: host.WorkspaceID, ID: string(host.ID)})
		if admission == QueueBackpressured || admission == QueueShuttingDown {
			return e.retryLater(ctx, delivery, "profile_fanout_backpressured")
		}
	}
	return e.acknowledge(ctx, envelope.ID)
}

func (e *Engine) acknowledge(ctx context.Context, id resource.ID) error {
	return e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, id, e.now())
}

func (e *Engine) quarantine(ctx context.Context, id resource.ID, reason string) error {
	return e.deps.Outbox.Quarantine(ctx, eventing.ConsumerControlManager, e.ownerID, id, e.now(), reason)
}

// retryLater gives the event back with a delay that grows with its attempts.
func (e *Engine) retryLater(ctx context.Context, delivery eventing.ClaimedEvent, reason string) error {
	return e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, delivery.Envelope.ID, e.now().Add(outboxRetryDelay(delivery.Attempt)), reason)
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
	// Outside the lease, which is given back first.
	defer func() {
		if recovered := recover(); recovered != nil {
			// The log has the cause; the retry path only sees a generic error.
			e.panics.reconcile.Report(recovered, "controller", controller.Name(), "kind", key.Kind,
				"workspace_id", key.WorkspaceID, "resource_id", key.ID)
			retErr = errors.New("controller panic")
		}
	}()
	if err := r.limiter.Wait(ctx); err != nil {
		return result, err
	}
	onStart()
	var lease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		sent := time.Now()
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
		ctx = resource.WithLeaseFence(ctx, lease.Fence())
		held, kept := e.keepResourceLease(ctx, lease, sent)
		ctx = held
		defer func() { //nolint:contextcheck // the lease is released after ctx is cancelled
			kept.Stop()
			releaseCtx, releaseCancel := context.WithTimeout(context.Background(), 2*time.Second)
			if err := e.deps.Leases.ReleaseResourceLease(releaseCtx, lease); err != nil && !errors.Is(err, context.Canceled) {
				e.deps.Logger.Warn("resource lease release failed", "error_class", errorClass(err), "error", err)
			}
			releaseCancel()
			if kept.Lost() {
				retErr = errors.Join(retErr, errors.New("resource lease lost"))
			}
		}()
	}
	return controller.Reconcile(ctx, key)
}

// keepResourceLease renews a lease taken at sent while its reconcile runs. A
// renewal that fails is tried again; the reconcile ends before the lease does.
func (e *Engine) keepResourceLease(ctx context.Context, lease resource.Lease, sent time.Time) (context.Context, *leasekeep.Keeper) {
	ttl := e.cfg.ResourceLeaseTTL
	warn := func(err error) {
		e.deps.Logger.Warn("resource lease renewal failed", "error_class", errorClass(err), "error", err)
	}
	return leasekeep.Start(ctx, leasekeep.Config{TTL: ttl, Every: ttl / 3, Failed: warn, Lost: warn,
		Renew: func(ctx context.Context) error {
			_, ok, err := e.deps.Leases.RenewResourceLease(ctx, lease, e.now(), ttl)
			if err == nil && !ok {
				return leasekeep.ErrGone
			}
			return err
		}}, sent.Add(ttl))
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
