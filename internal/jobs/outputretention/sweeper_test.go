package outputretention

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type fakeExpirer struct {
	mu      sync.Mutex
	results []resource.OutputExpiry
	err     error
	cutoffs []time.Time
	limits  []int
}

func (f *fakeExpirer) ExpireOperationOutput(_ context.Context, cutoff time.Time, limit int) (resource.OutputExpiry, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cutoffs, f.limits = append(f.cutoffs, cutoff), append(f.limits, limit)
	if f.err != nil {
		return resource.OutputExpiry{}, f.err
	}
	if len(f.results) == 0 {
		return resource.OutputExpiry{}, nil
	}
	r := f.results[0]
	f.results = f.results[1:]
	return r, nil
}

func TestNewRequiresStoreAndPositiveRetention(t *testing.T) {
	if _, err := New(nil, time.Hour, nil, nil); err == nil {
		t.Fatal("nil store accepted")
	}
	if _, err := New(&fakeExpirer{}, 0, nil, nil); err == nil {
		t.Fatal("zero retention accepted")
	}
}

func TestOnceUsesCutoffAndDrainsFullBatches(t *testing.T) {
	fake := &fakeExpirer{results: []resource.OutputExpiry{{Operations: batch, Targets: batch}, {Operations: 3, Targets: 5}}}
	s, err := New(fake, 48*time.Hour, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if err := s.Once(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(fake.cutoffs) != 2 || fake.limits[0] != batch {
		t.Fatalf("calls = %d limits %v, want 2 calls bounded by the batch size", len(fake.cutoffs), fake.limits)
	}
	if want := now.Add(-48 * time.Hour); !fake.cutoffs[0].Equal(want) {
		t.Fatalf("cutoff = %v, want %v", fake.cutoffs[0], want)
	}
}

func TestOnceReturnsStoreError(t *testing.T) {
	boom := errors.New("database down")
	s, _ := New(&fakeExpirer{err: boom}, time.Hour, nil, nil)
	if err := s.Once(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("Once = %v, want the store error", err)
	}
}

func TestStartSweepsAndStopsWithContext(t *testing.T) {
	fake := &fakeExpirer{}
	s, _ := New(fake, time.Hour, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Start(ctx) }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fake.calls() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Start returned %v", err)
	}
}

func (f *fakeExpirer) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.cutoffs)
}
