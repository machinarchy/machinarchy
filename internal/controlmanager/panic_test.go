package controlmanager

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
)

// hookOutbox calls its hooks before it does what fakeOutbox does.
type hookOutbox struct {
	*fakeOutbox
	claim, prune func()
	acknowledge  func(resource.ID)
}

func (o hookOutbox) Claim(ctx context.Context, consumer, owner string, now time.Time, lease time.Duration, limit int) ([]eventing.ClaimedEvent, error) {
	if o.claim != nil {
		o.claim()
	}
	return o.fakeOutbox.Claim(ctx, consumer, owner, now, lease, limit)
}

func (o hookOutbox) Acknowledge(ctx context.Context, consumer, owner string, id resource.ID, now time.Time) error {
	if o.acknowledge != nil {
		o.acknowledge(id)
	}
	return o.fakeOutbox.Acknowledge(ctx, consumer, owner, id, now)
}

func (o hookOutbox) Prune(context.Context, time.Time, int) (int64, error) {
	if o.prune != nil {
		o.prune()
	}
	return 0, nil
}

func newPanicEngine(t *testing.T, registerer prometheus.Registerer, logger *slog.Logger, outbox eventing.OutboxStore, leases resource.LeaseStore, list func() error) *Engine {
	t.Helper()
	cfg := DefaultConfig()
	cfg.Workers, cfg.OutboxPollInterval, cfg.ResyncInterval, cfg.ShutdownTimeout = 1, jobtest.Every, jobtest.Every, 2*time.Second
	engine, err := NewEngine(Dependencies{Outbox: outbox, Leases: leases, Logger: logger, Registerer: registerer}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(controllerFunc{name: "widget", kind: widgetKind,
		run: func(context.Context, ResourceKey) (ReconcileResult, error) { return ReconcileResult{}, nil },
		list: func(context.Context, ResourceKey, int) ([]ResourceKey, error) {
			if list == nil {
				return nil, nil
			}
			return nil, list()
		}}); err != nil {
		t.Fatal(err)
	}
	return engine
}

func TestAPanicInALoopDoesNotEndTheEngine(t *testing.T) {
	t.Run("dispatch", func(t *testing.T) {
		jobtest.SurvivesPanic(t, "outbox-dispatch", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
			return newPanicEngine(t, registerer, logger, hookOutbox{fakeOutbox: &fakeOutbox{}, claim: work}, nil, nil).Start
		})
	})
	t.Run("clean-up", func(t *testing.T) {
		jobtest.SurvivesPanic(t, "outbox-prune", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
			engine := newPanicEngine(t, registerer, logger, hookOutbox{fakeOutbox: &fakeOutbox{}, prune: work}, nil, nil)
			return func(ctx context.Context) error {
				engine.pruneLoop(ctx, pruneTimes{first: time.Millisecond, retry: jobtest.Every, every: time.Hour})
				return nil
			}
		})
	})
	t.Run("resync", func(t *testing.T) {
		jobtest.SurvivesPanic(t, "resync", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
			var scans atomic.Int32
			return newPanicEngine(t, registerer, logger, &fakeOutbox{}, nil, func() error {
				if scans.Add(1) > 1 { // the first scan belongs to the start
					work()
				}
				return nil
			}).Start
		})
	})
}

// A scan that panicked gives its lease back, so that another replica can scan,
// and takes it again for its next try.
func TestAPanicInAScanKeepsNoLease(t *testing.T) {
	leases := &kindLeases{}
	var scans atomic.Int32
	engine := newPanicEngine(t, nil, slog.New(slog.DiscardHandler), &fakeOutbox{}, leases, func() error {
		if scans.Add(1) == 2 {
			panic("scan bug")
		}
		return nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- engine.Start(ctx) }()
	eventually(t, "the scan was not tried again", func() bool { return scans.Load() >= 3 })
	leases.mu.Lock()
	released := len(leases.released)
	leases.mu.Unlock()
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if released != 1 {
		t.Fatalf("scan lease released %d times before the stop, want once, after the panic", released)
	}
}

// The first scan tells whether the server is ready, so its panic still stops
// the start, as an error.
func TestAPanicInTheFirstScanStopsTheStart(t *testing.T) {
	leases := &kindLeases{}
	engine := newPanicEngine(t, nil, slog.New(slog.DiscardHandler), &fakeOutbox{}, leases, func() error { panic("scan bug") })
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := engine.Start(ctx); !errors.Is(err, telemetry.ErrPanicked) {
		t.Fatalf("Start = %v, want the panic as an error", err)
	}
	if engine.CheckReadiness(context.Background()) == nil {
		t.Error("ready after a first scan that panicked")
	}
	if len(leases.released) != 1 {
		t.Errorf("scan leases released = %v, want one", leases.released)
	}
}

// An event whose handling panics goes back with a delay, like one that failed,
// and does not hold up those behind it.
func TestAPanicOverOneEventGivesItBack(t *testing.T) {
	var events []eventing.ClaimedEvent
	for range 2 {
		id, _ := resource.NewResourceID()
		event, err := eventing.NewHostEvent(eventing.HostSpecChanged, 1, eventing.Subject{Kind: "host", ID: id, Generation: 1, Revision: 1}, "spec-changed", time.Now(), "", "", nil)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, eventing.ClaimedEvent{Envelope: event, Attempt: 1})
	}
	outbox := &fakeOutbox{deliveries: events}
	bad := events[0].Envelope.ID
	engine := newPanicEngine(t, nil, slog.New(slog.DiscardHandler), hookOutbox{fakeOutbox: outbox, acknowledge: func(id resource.ID) {
		if id == bad {
			panic("event bug")
		}
	}}, nil, nil)
	if err := engine.Register(controllerFunc{name: "host", kind: HostResourceKind}); err != nil {
		t.Fatal(err)
	}
	for _, r := range engine.controllers {
		r.queue = NewResourceQueue(8, time.Second, time.Minute)
		defer r.queue.Shutdown()
	}
	if err := engine.dispatchBatch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(outbox.retries) != 1 || outbox.retries[0] != bad {
		t.Errorf("given back = %v, want %v", outbox.retries, bad)
	}
	if len(outbox.acks) != 1 || outbox.acks[0] != events[1].Envelope.ID {
		t.Errorf("acknowledged = %v, want the event behind it", outbox.acks)
	}
}

// panickingLeases panics when a step takes its lease.
type panickingLeases struct{ flakyLeases }

func (*panickingLeases) AcquireResourceLease(context.Context, resource.Lease, time.Time, time.Duration) (resource.Lease, bool, error) {
	panic("lease bug")
}

type releasedLeases struct {
	flakyLeases
	released atomic.Int32
}

func (l *releasedLeases) ReleaseResourceLease(context.Context, resource.Lease) error {
	l.released.Add(1)
	return nil
}

// A panic in a step is counted, gives the lease back and is tried again; one
// outside the controller, such as in the store, does not end the process either.
func TestAPanicInAStep(t *testing.T) {
	released := &releasedLeases{}
	for name, leases := range map[string]resource.LeaseStore{"controller": released, "lease": &panickingLeases{}} {
		t.Run(name, func(t *testing.T) {
			registry, logs := prometheus.NewRegistry(), &lockedBuffer{}
			engine := newPanicEngine(t, registry, slog.New(slog.NewTextHandler(logs, nil)), &fakeOutbox{}, leases, nil)
			r := engine.controllers[widgetKind]
			var stepCtx context.Context
			r.controller = controllerFunc{name: "widget", kind: widgetKind, run: func(ctx context.Context, _ ResourceKey) (ReconcileResult, error) {
				stepCtx = ctx
				panic("step bug")
			}}
			_, err := engine.reconcile(context.Background(), r, ResourceKey{Kind: widgetKind, WorkspaceID: 1, ID: "w"}, func() {})
			if err == nil || isPermanent(err) {
				t.Fatalf("reconcile = %v, want an error that is tried again", err)
			}
			if got := jobtest.Panics(t, registry, "reconcile"); got != 1 {
				t.Errorf("panics counted = %v, want 1", got)
			}
			if text := logs.String(); strings.Contains(text, "bug\"") || !strings.Contains(text, "resource_id=w") || !strings.Contains(text, "goroutine") {
				t.Errorf("log = %s", text)
			}
			if name == "controller" && (stepCtx.Err() == nil || released.released.Load() != 1) {
				t.Errorf("context %v, lease released %d times; want it ended and released once", stepCtx.Err(), released.released.Load())
			}
		})
	}
}
