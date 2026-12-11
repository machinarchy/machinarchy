package controlmanager

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

const testScheduleID resource.ID = "00000000-0000-4000-8000-000000000001"

// fakeSchedules is one schedule and a firer that advances it by an hour.
type fakeSchedules struct {
	mu      sync.Mutex
	next    *time.Time
	enabled bool
	gone    bool
	err     error
	fired   int
}

func (f *fakeSchedules) ListScheduleKeys(_ context.Context, after resource.ScheduleKey, _ int) ([]resource.ScheduleKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.enabled || after.ID != "" {
		return nil, f.err
	}
	return []resource.ScheduleKey{{WorkspaceID: 1, ID: testScheduleID}}, f.err
}

func (f *fakeSchedules) GetSchedule(context.Context, domain.WorkspaceID, string) (*resource.Schedule, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.gone {
		return nil, resource.ErrScheduleNotFound
	}
	return &resource.Schedule{ID: testScheduleID, WorkspaceID: 1, Enabled: f.enabled, Status: resource.ScheduleStatus{NextFireAt: f.next}}, nil
}

func (f *fakeSchedules) FireSchedule(_ context.Context, _ domain.WorkspaceID, _ resource.ID, now time.Time) (*resource.ScheduleFiring, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	f.fired++
	next := now.Add(time.Hour)
	f.next = &next
	return &resource.ScheduleFiring{Outcome: resource.FiringFired}, nil
}

func (f *fakeSchedules) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fired
}

func TestSchedulerReconcile(t *testing.T) {
	now := time.Date(2027, 1, 1, 3, 0, 0, 0, time.UTC)
	key := ResourceKey{Kind: ScheduleResourceKind, WorkspaceID: 1, ID: string(testScheduleID)}
	at := func(d time.Duration) *time.Time { v := now.Add(d); return &v }
	broken := errors.New("storage is down")
	for name, tc := range map[string]struct {
		store   *fakeSchedules
		fired   int
		requeue time.Duration
		err     error
	}{
		"due":                        {store: &fakeSchedules{enabled: true, next: at(0)}, fired: 1, requeue: scheduleMaxRequeue},
		"not yet due":                {store: &fakeSchedules{enabled: true, next: at(time.Minute)}, requeue: time.Minute},
		"far ahead is capped":        {store: &fakeSchedules{enabled: true, next: at(24 * time.Hour)}, requeue: scheduleMaxRequeue},
		"disabled":                   {store: &fakeSchedules{next: at(0)}},
		"deleted":                    {store: &fakeSchedules{gone: true}},
		"a failed firing is retried": {store: &fakeSchedules{enabled: true, next: at(0), err: broken}, err: broken},
	} {
		s, err := NewScheduler(SchedulerDependencies{Schedules: tc.store, Firer: tc.store})
		if err != nil {
			t.Fatal(err)
		}
		s.now = func() time.Time { return now }
		result, err := s.Reconcile(context.Background(), key)
		if !errors.Is(err, tc.err) || tc.store.fired != tc.fired || result.RequeueAfter != tc.requeue {
			t.Errorf("%s: Reconcile() = %+v, %v after %d firings", name, result, err, tc.store.fired)
		}
	}
}

// pushOutbox delivers each pushed event once.
type pushOutbox struct {
	fakeOutbox
	pending []eventing.ClaimedEvent
}

func (o *pushOutbox) push(event eventing.Envelope) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.pending = append(o.pending, eventing.ClaimedEvent{Envelope: event, Attempt: 1})
}

func (o *pushOutbox) Claim(context.Context, string, string, time.Time, time.Duration, int) ([]eventing.ClaimedEvent, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	claimed := o.pending
	o.pending = nil
	return claimed, nil
}

func waitUntil(t *testing.T, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal("timed out")
		}
		time.Sleep(10 * time.Millisecond) // poll interval of a deadline-bounded wait
	}
}

// The engine fires a due schedule on its own, and a write that moves the next
// firing is picked up by its event, without waiting for a resync or the
// earlier requeue.
func TestEngineRunsTheSchedulerAndWakesOnAScheduleEvent(t *testing.T) {
	later := time.Now().Add(time.Hour)
	store := &fakeSchedules{enabled: true, next: &later}
	scheduler, err := NewScheduler(SchedulerDependencies{Schedules: store, Firer: store})
	if err != nil {
		t.Fatal(err)
	}
	outbox := &pushOutbox{}
	cfg := DefaultConfig()
	cfg.OutboxPollInterval = 10 * time.Millisecond
	engine, err := NewEngine(Dependencies{Outbox: outbox}, cfg)
	if err != nil {
		t.Fatal(err)
	}
	settings := scheduler.Settings()
	settings.ResyncInterval = time.Hour
	if err := engine.Register(scheduler, settings); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- engine.Start(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Start() = %v", err)
		}
	})
	waitUntil(t, func() bool { return engine.CheckReadiness(ctx) == nil })
	time.Sleep(100 * time.Millisecond) // let the first step requeue for an hour
	if store.count() != 0 {
		t.Fatal("fired before its time")
	}

	store.mu.Lock()
	now := time.Now()
	store.next = &now
	store.mu.Unlock()
	event, err := eventing.NewScheduleEvent(1, testScheduleID, 2, now)
	if err != nil {
		t.Fatal(err)
	}
	outbox.push(event)
	waitUntil(t, func() bool { return store.count() == 1 })
}
