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

// fakeTokens prunes API tokens, or enrolment tokens.
type fakeTokens struct{ fakePruner }

func (f *fakeTokens) PruneAPITokens(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	return f.PruneSessions(ctx, cutoff, limit)
}

func (f *fakeTokens) PruneEnrollmentTokens(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	return f.PruneSessions(ctx, cutoff, limit)
}

func fakeStores() Stores {
	return Stores{Sessions: &fakePruner{}, Logins: &fakeLogins{}, Audit: &fakeAudit{}, APITokens: &fakeTokens{}, EnrollmentTokens: &fakeTokens{}}
}

func TestNewRequiresEveryStore(t *testing.T) {
	for name, without := range map[string]func(*Stores){
		"sessions": func(s *Stores) { s.Sessions = nil }, "logins": func(s *Stores) { s.Logins = nil }, "audit": func(s *Stores) { s.Audit = nil },
		"API tokens": func(s *Stores) { s.APITokens = nil }, "enrolment tokens": func(s *Stores) { s.EnrollmentTokens = nil },
	} {
		stores := fakeStores()
		without(&stores)
		if _, err := New(stores, nil, nil); err == nil {
			t.Errorf("a missing store for %s was accepted", name)
		}
	}
}

func TestOnceUsesCutoffAndDrainsFullBatches(t *testing.T) {
	fake := &fakePruner{results: []int{batch, 3}}
	logins := &fakeLogins{results: []int{batch, 1}}
	audit := &fakeAudit{results: []int{batch, 0}}
	apiTokens, enrollment := &fakeTokens{fakePruner{results: []int{batch, 2}}}, &fakeTokens{fakePruner{results: []int{batch, batch, 0}}}
	s, err := New(Stores{fake, logins, audit, apiTokens, enrollment}, nil, nil)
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
	for name, tokens := range map[string]*fakeTokens{"API": apiTokens, "enrolment": enrollment} {
		want := map[string]int{"API": 2, "enrolment": 3}[name]
		if len(tokens.cutoffs) != want || tokens.limits[0] != batch || !tokens.cutoffs[0].Equal(now.Add(-90*24*time.Hour)) {
			t.Fatalf("prunes of %s tokens before %v with limits %v, want %d bounded ones, 90 days back", name, tokens.cutoffs, tokens.limits, want)
		}
	}
}

func TestOnceReportsStoreFailure(t *testing.T) {
	boom := errors.New("boom")
	logins, audit := &fakeLogins{}, &fakeAudit{}
	apiTokens, enrollment := &fakeTokens{fakePruner{err: boom}}, &fakeTokens{}
	s, _ := New(Stores{&fakePruner{err: boom}, logins, audit, apiTokens, enrollment}, nil, nil)
	if err := s.Once(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Once = %v, want the store error", err)
	}
	if len(logins.nows) != 1 || len(audit.limits) != 1 || apiTokens.calls() != 1 || enrollment.calls() != 1 {
		t.Fatal("a failed session prune kept the others from theirs")
	}
}

func TestStartStopsWithContext(t *testing.T) {
	fake := &fakePruner{}
	stores := fakeStores()
	stores.Sessions = fake
	s, _ := New(stores, nil, nil)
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
