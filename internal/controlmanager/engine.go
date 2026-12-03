// Package controlmanager runs the level-triggered, edge-driven resource
// reconciliation pipeline. Imperative Operations use a separate worker path.
package controlmanager

import (
	"context"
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
		ListHostsByAccessProfile(context.Context, int, resource.ID) ([]resource.HostKey, error)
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
	queue        *ResourceQueue
	limiter      *rate.Limiter
	controllers  map[ResourceKind]Controller
	ownerID      string
	mu           sync.Mutex
	resyncLeases map[ResourceKind]resource.Lease // scan leases held now
	started      bool
	ready        atomic.Bool
	initialScan  atomic.Bool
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
	engine := &Engine{deps: deps, cfg: cfg, limiter: rate.NewLimiter(cfg.RateLimitPerSecond, cfg.RateBurst),
		controllers: make(map[ResourceKind]Controller), resyncLeases: make(map[ResourceKind]resource.Lease), ownerID: string(id)}
	engine.metrics = newEngineMetrics(deps.Registerer, engine.queueDepth)
	return engine, nil
}

func (e *Engine) queueDepth() float64 {
	e.mu.Lock()
	queue := e.queue
	e.mu.Unlock()
	if queue == nil {
		return 0
	}
	return float64(queue.Len())
}

func (e *Engine) Register(controller Controller) error {
	if e == nil || controller == nil || controller.Kind() == "" || controller.Name() == "" {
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
	e.controllers[controller.Kind()] = controller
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
func (e *Engine) Start(ctx context.Context) error {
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
	e.queue = NewResourceQueue(e.cfg.QueueCapacity, e.cfg.RetryBaseDelay, e.cfg.RetryMaxDelay)
	e.mu.Unlock()

	admissionCtx, stopAdmission := context.WithCancel(ctx)
	workCtx, cancelWork := context.WithCancel(context.Background())
	var background sync.WaitGroup
	var workers sync.WaitGroup
	for i := 0; i < e.cfg.Workers; i++ {
		workers.Add(1)
		go func() { defer workers.Done(); e.worker(workCtx) }()
	}
	background.Add(1)
	go func() { defer background.Done(); e.dispatchLoop(admissionCtx) }()

	// Registration is closed, so the map is read without the lock from here.
	leaseHeld := make(map[ResourceKind]bool, len(e.controllers))
	for kind, controller := range e.controllers {
		err := e.resync(admissionCtx, controller)
		if err != nil && !errors.Is(err, errResyncLeaseHeld) {
			e.deps.Logger.Error("Control Manager startup resync failed", "kind", kind, "error_class", errorClass(err), "error", err)
			stopAdmission()
			e.queue.Shutdown()
			cancelWork()
			workers.Wait()
			background.Wait()
			e.releaseResyncLeases()
			return fmt.Errorf("startup resync of %s: %w", kind, err)
		}
		leaseHeld[kind] = errors.Is(err, errResyncLeaseHeld)
	}
	e.initialScan.Store(true)
	e.ready.Store(true)
	for kind, controller := range e.controllers {
		background.Add(1)
		go func() {
			defer background.Done()
			e.periodicResync(admissionCtx, controller, leaseHeld[kind])
		}()
	}
	<-ctx.Done()
	e.ready.Store(false)
	stopAdmission()
	e.queue.Shutdown()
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
	e.releaseResyncLeases()
	return nil
}

func (e *Engine) dispatchLoop(ctx context.Context) {
	ticker := time.NewTicker(e.cfg.OutboxPollInterval)
	defer ticker.Stop()
	nextPrune := time.Now().Add(24 * time.Hour)
	for {
		if err := e.dispatchBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			e.deps.Logger.Warn("outbox dispatch failed", "error_class", errorClass(err), "error", err)
		}
		if time.Now().After(nextPrune) {
			if _, err := e.deps.Outbox.Prune(ctx, time.Now()); err != nil {
				e.deps.Logger.Warn("outbox retention pass failed", "error_class", errorClass(err), "error", err)
			}
			nextPrune = time.Now().Add(24 * time.Hour)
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
	claimed, err := e.deps.Outbox.Claim(ctx, eventing.ConsumerControlManager, e.ownerID, time.Now().UTC(), e.cfg.OutboxLeaseDuration, 32)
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
		return e.deps.Outbox.Retry(releaseCtx, eventing.ConsumerControlManager, e.ownerID, id, time.Now().Add(time.Second), "dispatcher_stopping")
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
			if quarantineErr := e.deps.Outbox.Quarantine(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now(), "unsupported_or_invalid_event"); quarantineErr != nil {
				return quarantineErr
			}
			e.metrics.deliveries.WithLabelValues("quarantined").Inc()
			continue
		}
		if envelope.Type == eventing.AccessProfileChanged {
			if e.deps.Profiles == nil {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now().Add(outboxRetryDelay(delivery.Attempt)), "profile_repository_unavailable"); retryErr != nil {
					return retryErr
				}
				continue
			}
			profileID := envelope.Subject.ID
			hosts, listErr := e.deps.Profiles.ListHostsByAccessProfile(ctx, envelope.WorkspaceID, profileID)
			if listErr != nil {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now().Add(outboxRetryDelay(delivery.Attempt)), "profile_host_lookup_failed"); retryErr != nil {
					return retryErr
				}
				continue
			}
			backpressured := false
			for _, host := range hosts {
				admission := e.queue.Add(ResourceKey{Kind: HostResourceKind, WorkspaceID: host.WorkspaceID, ID: string(host.ID)})
				if admission == QueueBackpressured || admission == QueueShuttingDown {
					backpressured = true
					break
				}
			}
			if backpressured {
				if retryErr := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now().Add(outboxRetryDelay(delivery.Attempt)), "profile_fanout_backpressured"); retryErr != nil {
					return retryErr
				}
				continue
			}
			if err := e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now()); err != nil {
				return err
			}
			continue
		}
		key := ResourceKey{Kind: ResourceKind(envelope.Subject.Kind), WorkspaceID: envelope.WorkspaceID, ID: string(envelope.Subject.ID)}
		if _, ok := e.controllers[key.Kind]; !ok {
			if quarantineErr := e.deps.Outbox.Quarantine(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now(), "no_registered_controller"); quarantineErr != nil {
				return quarantineErr
			}
			continue
		}
		admission := e.queue.Add(key)
		switch admission {
		case QueueAccepted, QueueCoalesced:
			if err := e.deps.Outbox.Acknowledge(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now()); err != nil {
				return err
			}
		case QueueBackpressured:
			if err := e.deps.Outbox.Retry(ctx, eventing.ConsumerControlManager, e.ownerID, envelope.ID, time.Now().Add(outboxRetryDelay(delivery.Attempt)), "queue_backpressured"); err != nil {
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
func (e *Engine) periodicResync(ctx context.Context, controller Controller, leaseHeld bool) {
	delay := jitterInterval(e.cfg.ResyncInterval)
	if leaseHeld {
		delay = jitterInterval(e.cfg.ResyncInterval / 4)
	}
	for {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		err := e.resync(ctx, controller)
		if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, errResyncLeaseHeld) {
			e.deps.Logger.Warn("periodic Control Manager resync failed", "kind", controller.Kind(), "error_class", errorClass(err), "error", err)
		}
		delay = jitterInterval(e.cfg.ResyncInterval)
		if errors.Is(err, errResyncLeaseHeld) {
			delay = jitterInterval(e.cfg.ResyncInterval / 4)
		}
	}
}

// errResyncLeaseHeld: another replica holds the scan lease.
var errResyncLeaseHeld = errors.New("another Control Manager holds the resync lease")

// resync queues every key the controller lists, under that kind's scan lease.
func (e *Engine) resync(ctx context.Context, controller Controller) error {
	kind := controller.Kind()
	var scanLease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		var err error
		// The scan covers every workspace; a lease row must name an existing
		// one.
		scanLease, acquired, err = e.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: "resync", WorkspaceID: domain.DefaultWorkspaceID, ID: string(kind), Owner: e.ownerID,
		}, time.Now(), e.resyncLeaseTTL())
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
			renewed, ok, err := e.deps.Leases.RenewResourceLease(ctx, scanLease, time.Now(), e.resyncLeaseTTL())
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
			for {
				admission := e.queue.Add(key)
				if admission == QueueAccepted || admission == QueueCoalesced {
					break
				}
				if admission == QueueShuttingDown {
					return context.Canceled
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

// resyncLeaseTTL keeps the scan lease until just after the holder's next
// scan (interval plus a quarter, more than the ±10 % jitter), so scans stay
// one per interval cluster-wide, and a crashed holder blocks the others for
// at most that long. It was twice the interval with a 2-minute floor
// (AUDIT/20 F20-08).
func (e *Engine) resyncLeaseTTL() time.Duration {
	ttl := e.cfg.ResyncInterval + e.cfg.ResyncInterval/4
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

func (e *Engine) worker(ctx context.Context) {
	for {
		key, ok := e.queue.Get(ctx)
		if !ok {
			return
		}
		controller := e.controllers[key.Kind]
		if controller == nil {
			e.queue.Forget(key)
			e.queue.Done(key)
			continue
		}
		started := time.Now()
		result, err := e.reconcile(ctx, controller, key)
		e.metrics.duration.WithLabelValues(controller.Name()).Observe(time.Since(started).Seconds())
		if err != nil {
			e.deps.Logger.Warn("resource reconciliation failed", "controller", controller.Name(), "error_class", errorClass(err), "error", err)
			if !isPermanent(err) {
				e.metrics.reconciles.WithLabelValues(controller.Name(), "retry").Inc()
				_ = e.queue.AddRateLimited(key)
			} else {
				e.metrics.reconciles.WithLabelValues(controller.Name(), "permanent_error").Inc()
				e.queue.Forget(key)
			}
		} else {
			e.metrics.reconciles.WithLabelValues(controller.Name(), "success").Inc()
			e.queue.Forget(key)
			if result.RequeueAfter > 0 {
				_ = e.queue.AddAfter(key, result.RequeueAfter)
			}
		}
		e.queue.Done(key)
	}
}

func (e *Engine) reconcile(parent context.Context, controller Controller, key ResourceKey) (result ReconcileResult, retErr error) {
	ctx, cancel := context.WithTimeout(parent, e.cfg.ReconcileTimeout)
	defer cancel()
	if err := e.limiter.Wait(ctx); err != nil {
		return result, err
	}
	var lease resource.Lease
	if e.deps.Leases != nil {
		var acquired bool
		lease, acquired, retErr = e.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: string(key.Kind), WorkspaceID: key.WorkspaceID, ID: key.ID, Owner: e.ownerID,
		}, time.Now(), e.cfg.ResourceLeaseTTL)
		if retErr != nil {
			return result, retErr
		}
		if !acquired {
			_ = e.queue.AddAfter(key, time.Second)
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
					_, ok, err := e.deps.Leases.RenewResourceLease(leaseCtx, lease, time.Now(), e.cfg.ResourceLeaseTTL)
					if err != nil || !ok {
						close(lost)
						stopLease()
						return
					}
				}
			}
		}()
		defer func() {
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
