package sessionprune

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type fakePruner struct {
	mu      sync.Mutex
	results []int
	err     error
	cutoffs []time.Time
	limits  []int
}

func (f *fakePruner) PruneSessions(_ context.Context, cutoff time.Time, limit int) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutoffs, f.limits = append(f.cutoffs, cutoff), append(f.limits, limit)
	if f.err != nil {
		return 0, f.err
	}
	if len(f.results) == 0 {
		return 0, nil
	}
	n := f.results[0]
	f.results = f.results[1:]
	return n, nil
}

type fakeLogins struct {
	results []int
	nows    []time.Time
}

func (f *fakeLogins) PruneLoginFailures(_ context.Context, now time.Time, _ int) (int, error) {
	f.nows = append(f.nows, now)
	if len(f.results) == 0 {
		return 0, nil
	}
	n := f.results[0]
	f.results = f.results[1:]
	return n, nil
}

type fakeAudit struct{ results, limits []int }

func (f *fakeAudit) RemovePrunedAuditEvents(_ context.Context, limit int) (int, error) {
	f.limits = append(f.limits, limit)
	if len(f.results) == 0 {
		return 0, nil
	}
	n := f.results[0]
	f.results = f.results[1:]
	return n, nil
}

func (f *fakePruner) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cutoffs)
}

func TestNewRequiresStore(t *testing.T) {
	if _, err := New(nil, &fakeLogins{}, &fakeAudit{}, nil, nil); err == nil {
		t.Fatal("nil session store accepted")
	}
	if _, err := New(&fakePruner{}, nil, &fakeAudit{}, nil, nil); err == nil {
		t.Fatal("nil login failure store accepted")
	}
	if _, err := New(&fakePruner{}, &fakeLogins{}, nil, nil, nil); err == nil {
		t.Fatal("nil audit store accepted")
	}
}

func TestOnceUsesCutoffAndDrainsFullBatches(t *testing.T) {
	fake := &fakePruner{results: []int{batch, 3}}
	logins := &fakeLogins{results: []int{batch, 1}}
	audit := &fakeAudit{results: []int{batch, 0}}
	s, err := New(fake, logins, audit, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if err := s.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.cutoffs) != 2 || fake.limits[0] != batch {
		t.Fatalf("calls = %d limits %v, want 2 bounded calls", len(fake.cutoffs), fake.limits)
	}
	if want := now.Add(-domain.SessionHistory); !fake.cutoffs[0].Equal(want) {
		t.Fatalf("cutoff = %v, want %v", fake.cutoffs[0], want)
	}
	if len(logins.nows) != 2 || !logins.nows[0].Equal(now) {
		t.Fatalf("prunes of failed logins at %v, want 2 at %v", logins.nows, now)
	}
	if len(audit.limits) != 2 || audit.limits[0] != batch {
		t.Fatalf("deletions of pruned audit events with limits %v, want 2 bounded ones", audit.limits)
	}
}

func TestOnceReportsStoreFailure(t *testing.T) {
	boom := errors.New("boom")
	logins, audit := &fakeLogins{}, &fakeAudit{}
	s, _ := New(&fakePruner{err: boom}, logins, audit, nil, nil)
	if err := s.Once(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Once = %v, want the store error", err)
	}
	if len(logins.nows) != 1 || len(audit.limits) != 1 {
		t.Fatal("a failed session prune kept the others from theirs")
	}
}

func TestStartStopsWithContext(t *testing.T) {
	fake := &fakePruner{}
	s, _ := New(fake, &fakeLogins{}, &fakeAudit{}, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	for i := 0; i < 200 && fake.calls() == 0; i++ {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if fake.calls() == 0 {
		t.Fatal("no sweep ran at start")
	}
}
