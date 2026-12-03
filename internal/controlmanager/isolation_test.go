package controlmanager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

func widgetKeys(n int) []ResourceKey {
	keys := make([]ResourceKey, n)
	for i := range keys {
		keys[i] = ResourceKey{Kind: widgetKind, WorkspaceID: 1, ID: fmt.Sprintf("w%04d", i)}
	}
	return keys
}

// sample returns the metric of name for one controller, nil when absent.
func sample(t *testing.T, registry *prometheus.Registry, name, controller string) *dto.Metric {
	t.Helper()
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	for _, family := range families {
		if family.GetName() != name {
			continue
		}
		for _, metric := range family.GetMetric() {
			for _, label := range metric.GetLabel() {
				if label.GetName() == "controller" && label.GetValue() == controller {
					return metric
				}
			}
		}
	}
	return nil
}

// TestFloodedControllerDoesNotStarveAnother is the ADR-074 §2 exit check: one
// controller with slow steps and a full queue must leave the Host controller's
// p95 queue wait under its bound.
func TestFloodedControllerDoesNotStarveAnother(t *testing.T) {
	const hosts, bound = 20, 1.0 // seconds; a histogram bucket boundary
	keys := &fakeHostKeys{}
	for range hosts {
		id, err := resource.NewResourceID()
		if err != nil {
			t.Fatal(err)
		}
		keys.keys = append(keys.keys, resource.HostKey{WorkspaceID: 1, ID: id})
	}
	registry := prometheus.NewRegistry()
	cfg := DefaultConfig()
	cfg.OutboxPollInterval, cfg.ResyncInterval, cfg.ShutdownTimeout = 10*time.Millisecond, time.Hour, 100*time.Millisecond
	engine, err := NewEngine(Dependencies{Outbox: &fakeOutbox{}, Registerer: registry}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The flood is registered with more keys than its queue holds and steps
	// that never finish on their own, so its startup scan stays blocked.
	if err := engine.Register(controllerFunc{name: "flood", kind: widgetKind, list: pagedLister(widgetKeys(100)),
		run: func(ctx context.Context, _ ResourceKey) (ReconcileResult, error) {
			<-ctx.Done()
			return ReconcileResult{}, ctx.Err()
		}}, ControllerConfig{Workers: 2, QueueCapacity: 8}); err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(controllerFunc{name: "host", kind: HostResourceKind, list: hostLister(keys),
		run: func(context.Context, ResourceKey) (ReconcileResult, error) { return ReconcileResult{}, nil }}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- engine.Start(ctx) }()
	defer cancel()

	deadline := time.After(5 * time.Second)
	for {
		if m := sample(t, registry, "machinarchy_controlmanager_queue_wait_seconds", "host"); m.GetHistogram().GetSampleCount() >= hosts {
			var within uint64
			for _, bucket := range m.GetHistogram().GetBucket() {
				if bucket.GetUpperBound() == bound {
					within = bucket.GetCumulativeCount()
				}
			}
			if total := m.GetHistogram().GetSampleCount(); float64(within) < 0.95*float64(total) {
				t.Fatalf("only %d of %d host steps waited under %gs", within, total, bound)
			}
			break
		}
		select {
		case <-deadline:
			t.Fatal("host steps did not run while the other controller was flooded")
		case <-time.After(10 * time.Millisecond):
		}
	}
	// The flood's scan runs on its own goroutine: wait until it has filled
	// the queue and been refused.
	for {
		depth := sample(t, registry, "machinarchy_controlmanager_queue_depth", "flood").GetGauge().GetValue()
		dropped := sample(t, registry, "machinarchy_controlmanager_queue_dropped_total", "flood").GetCounter().GetValue()
		if depth >= 8 && dropped >= 1 {
			break
		}
		select {
		case <-deadline:
			t.Fatalf("flooded queue depth = %v, refused keys = %v; want a full queue", depth, dropped)
		case <-time.After(10 * time.Millisecond):
		}
	}
	// Shutdown while a scan is blocked and both flood workers are busy ends
	// within the one drain budget.
	began := time.Now()
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("engine did not stop")
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Fatalf("shutdown took %s", took)
	}
}

func TestRegisterRefusesOutOfRangeSettings(t *testing.T) {
	for name, settings := range map[string]ControllerConfig{
		"workers negative":       {Workers: -1},
		"workers too many":       {Workers: MaxControllerWorkers + 1},
		"capacity negative":      {QueueCapacity: -1},
		"capacity too large":     {QueueCapacity: MaxQueueCapacity + 1},
		"rate negative":          {RateLimitPerSecond: -1},
		"rate too high":          {RateLimitPerSecond: MaxRatePerSecond + 1},
		"burst negative":         {RateBurst: -1},
		"burst too high":         {RateBurst: MaxRateBurst + 1},
		"timeout negative":       {StepTimeout: -time.Second},
		"timeout too long":       {StepTimeout: MaxStepTimeout + 1},
		"retry base negative":    {RetryBaseDelay: -time.Second},
		"retry base too long":    {RetryBaseDelay: MaxRetryBaseDelay + 1, RetryMaxDelay: MaxRetryDelay},
		"retry max below base":   {RetryBaseDelay: time.Minute, RetryMaxDelay: time.Second},
		"retry max beyond a day": {RetryMaxDelay: MaxRetryDelay + 1},
	} {
		t.Run(name, func(t *testing.T) {
			engine, err := NewEngine(Dependencies{Outbox: &fakeOutbox{}}, DefaultConfig())
			if err != nil {
				t.Fatal(err)
			}
			err = engine.Register(controllerFunc{name: "widget", kind: widgetKind}, settings)
			if !errors.Is(err, ErrInvalidControllerConfig) {
				t.Fatalf("Register(%+v) = %v, want ErrInvalidControllerConfig", settings, err)
			}
		})
	}
}

func TestRegisterBoundsTotalWorkersAndKeepsDefaults(t *testing.T) {
	engine, err := NewEngine(Dependencies{Outbox: &fakeOutbox{}}, DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(controllerFunc{name: "host", kind: HostResourceKind}); err != nil {
		t.Fatal(err)
	}
	want := ControllerConfig{Workers: 4, QueueCapacity: 1024, RateLimitPerSecond: 20, RateBurst: 20,
		StepTimeout: 30 * time.Second, RetryBaseDelay: time.Second, RetryMaxDelay: 5 * time.Minute}
	if got := engine.controllers[HostResourceKind].cfg; got != want {
		t.Fatalf("Host defaults = %+v, want %+v", got, want)
	}
	if err := engine.Register(controllerFunc{name: "host", kind: widgetKind}); !errors.Is(err, ErrDuplicateController) {
		t.Fatalf("duplicate controller name = %v", err)
	}
	for i := range 4 {
		err = engine.Register(controllerFunc{name: fmt.Sprint("c", i), kind: ResourceKind(fmt.Sprint("c", i))},
			ControllerConfig{Workers: MaxControllerWorkers})
		if (i < 3) != (err == nil) {
			t.Fatalf("controller %d: %v; the total of %d workers must be bounded", i, err, MaxTotalWorkers)
		}
	}
}

func TestFinishedOperationWakesItsOwner(t *testing.T) {
	finished := func(ownerKind, ownerID string) eventing.ClaimedEvent {
		id, _ := resource.NewResourceID()
		operationID, _ := resource.NewResourceID()
		data, err := json.Marshal(eventing.OperationFinish{Revision: 3, State: "Succeeded", OwnerKind: ownerKind, OwnerID: ownerID})
		if err != nil {
			t.Fatal(err)
		}
		event := eventing.Envelope{ID: id, Type: eventing.OperationFinished, SchemaVersion: 1, OccurredAt: time.Now(), Producer: "test",
			WorkspaceID: 1, Subject: eventing.Subject{Kind: "operation", ID: operationID, Generation: 3, Revision: 3}, Data: data}
		if err := event.Validate(); err != nil {
			t.Fatal(err)
		}
		return eventing.ClaimedEvent{Envelope: event, Attempt: 1}
	}
	outbox := &fakeOutbox{deliveries: []eventing.ClaimedEvent{finished("", ""), finished("unregistered", "u1"), finished(string(widgetKind), "w1")}}
	engine := newTestEngine(t, &fakeHostKeys{}, outbox, 1)
	woken := make(chan ResourceKey, 4)
	if err := engine.Register(controllerFunc{name: "widget", kind: widgetKind, list: pagedLister(nil),
		run: func(_ context.Context, key ResourceKey) (ReconcileResult, error) {
			woken <- key
			return ReconcileResult{}, nil
		}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- engine.Start(ctx) }()
	defer func() { cancel(); <-stopped }()
	select {
	case key := <-woken:
		if want := (ResourceKey{Kind: widgetKind, WorkspaceID: 1, ID: "w1"}); key != want {
			t.Fatalf("woke %+v, want %+v", key, want)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("the owner was not woken")
	}
	deadline := time.After(3 * time.Second)
	for {
		outbox.mu.Lock()
		acks := len(outbox.acks)
		outbox.mu.Unlock()
		if acks == 3 {
			return
		}
		select {
		case <-deadline:
			t.Fatalf("acknowledged %d of 3 deliveries", acks)
		case <-time.After(10 * time.Millisecond):
		}
	}
}
