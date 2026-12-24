package controlmanager

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

// pruneOutboxFake counts claims and answers each Prune through a function.
type pruneOutboxFake struct {
	*fakeOutbox
	claims atomic.Int32
	prunes atomic.Int32
	prune  func(ctx context.Context, call int32) (int64, error)
}

func (o *pruneOutboxFake) Claim(ctx context.Context, consumer, owner string, now time.Time, lease time.Duration, limit int) ([]eventing.ClaimedEvent, error) {
	o.claims.Add(1)
	return o.fakeOutbox.Claim(ctx, consumer, owner, now, lease, limit)
}

func (o *pruneOutboxFake) Prune(ctx context.Context, _ time.Time, _ int) (int64, error) {
	return o.prune(ctx, o.prunes.Add(1))
}

func newPruneEngine(t *testing.T, prune func(context.Context, int32) (int64, error)) (*Engine, *pruneOutboxFake) {
	t.Helper()
	outbox := &pruneOutboxFake{fakeOutbox: &fakeOutbox{}, prune: prune}
	engine := newTestEngine(t, &fakeHostKeys{}, outbox.fakeOutbox, 1)
	engine.deps.Outbox = outbox
	engine.cfg.OutboxPollInterval = 5 * time.Millisecond
	return engine, outbox
}

func eventually(t *testing.T, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// A server that is restarted more often than daily must still clean up its
// outbox: the first pass runs soon after the start, not 24 h later.
func TestOutboxCleanUpTimes(t *testing.T) {
	if defaultPruneTimes.first > 2*time.Minute || defaultPruneTimes.retry >= defaultPruneTimes.every {
		t.Fatalf("clean-up times = %+v", defaultPruneTimes)
	}
	// A failed pass is tried again after retry, a finished one after every.
	engine, outbox := newPruneEngine(t, func(_ context.Context, call int32) (int64, error) {
		if call == 1 {
			return 0, errors.New("database is away")
		}
		return 0, nil
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		engine.pruneLoop(ctx, pruneTimes{first: time.Millisecond, retry: time.Millisecond, every: time.Hour})
		close(done)
	}()
	eventually(t, "a failed clean-up was not tried again", func() bool { return outbox.prunes.Load() == 2 })
	time.Sleep(20 * time.Millisecond)
	if got := outbox.prunes.Load(); got != 2 {
		t.Fatalf("passes after a finished one = %d, want 2", got)
	}
	cancel()
	<-done
}

func TestEventsAreDeliveredDuringACleanUp(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	engine, outbox := newPruneEngine(t, func(ctx context.Context, _ int32) (int64, error) {
		close(entered)
		select {
		case <-release:
		case <-ctx.Done():
		}
		return 0, ctx.Err()
	})
	previous := defaultPruneTimes
	defaultPruneTimes.first = time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = engine.Start(ctx); close(done) }()
	defer func() { cancel(); <-done; defaultPruneTimes = previous }()
	<-entered
	before := outbox.claims.Load()
	eventually(t, "no event was claimed while a clean-up ran", func() bool { return outbox.claims.Load() >= before+3 })
	close(release)
}

// pruneLeases is one lease that can be held by another server or be lost.
type pruneLeases struct {
	mu       sync.Mutex
	held     bool
	renewals int // allowed before the lease is lost
	released int
}

func (l *pruneLeases) AcquireResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return lease, !l.held, nil
}

func (l *pruneLeases) RenewResourceLease(_ context.Context, lease resource.Lease, _ time.Time, _ time.Duration) (resource.Lease, bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.renewals--
	return lease, l.renewals >= 0, nil
}

func (l *pruneLeases) ReleaseResourceLease(ctx context.Context, _ resource.Lease) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.released++
	return ctx.Err()
}

func TestOutboxCleanUpRunsInBatchesUnderOneLease(t *testing.T) {
	batches := func(_ context.Context, call int32) (int64, error) {
		if call < 4 {
			return pruneBatch, nil
		}
		return 7, nil
	}
	for _, tc := range []struct {
		name    string
		leases  *pruneLeases
		deleted int64
		held    bool
		fails   bool
	}{
		{name: "one server without leases", deleted: 3*pruneBatch + 7},
		{name: "until nothing is left", leases: &pruneLeases{renewals: 10}, deleted: 3*pruneBatch + 7},
		{name: "another server cleans up", leases: &pruneLeases{held: true}, held: true, fails: true},
		{name: "the lease is lost", leases: &pruneLeases{renewals: 1}, deleted: 2 * pruneBatch, fails: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine, _ := newPruneEngine(t, batches)
			if tc.leases != nil {
				engine.deps.Leases = tc.leases
			}
			deleted, err := engine.pruneOutbox(context.Background(), 0)
			if deleted != tc.deleted || (err != nil) != tc.fails || errors.Is(err, errPruneLeaseHeld) != tc.held {
				t.Fatalf("pass = %d, %v; want %d", deleted, err, tc.deleted)
			}
			if tc.leases != nil && !tc.held && tc.leases.released != 1 {
				t.Fatalf("lease released %d times, want 1", tc.leases.released)
			}
		})
	}
	t.Run("stops between batches and gives the lease back", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		engine, outbox := newPruneEngine(t, func(context.Context, int32) (int64, error) { cancel(); return pruneBatch, nil })
		leases := &pruneLeases{renewals: 10}
		engine.deps.Leases = leases
		if deleted, err := engine.pruneOutbox(ctx, time.Hour); deleted != pruneBatch || !errors.Is(err, context.Canceled) {
			t.Fatalf("stopped pass = %d, %v", deleted, err)
		}
		if outbox.prunes.Load() != 1 || leases.released != 1 {
			t.Fatalf("batches = %d, releases = %d; want 1 and 1", outbox.prunes.Load(), leases.released)
		}
	})
}
