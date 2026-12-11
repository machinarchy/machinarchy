package factshistory

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

type history struct {
	resource.HostFactsHistoryRepository
	results []int64
	err     error
	cutoffs []time.Time
}

func (h *history) PruneHostFactsHistory(_ context.Context, cutoff time.Time, _ int) (int64, error) {
	h.cutoffs = append(h.cutoffs, cutoff)
	if len(h.results) == 0 {
		return 0, h.err
	}
	n := h.results[0]
	h.results = h.results[1:]
	return n, nil
}

func TestSweeperRepeatsFullBatchesAndReportsFailures(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	store := &history{results: []int64{batch, batch, 3}}
	sweeper, err := New(store, 24*time.Hour, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	sweeper.now = func() time.Time { return now }
	if err := sweeper.Once(context.Background()); err != nil || len(store.cutoffs) != 3 || !store.cutoffs[0].Equal(now.Add(-24*time.Hour)) {
		t.Fatalf("sweep = %v, cutoffs %v", err, store.cutoffs)
	}
	store.err = errors.New("down")
	if err := sweeper.Once(context.Background()); !errors.Is(err, store.err) {
		t.Fatalf("failed sweep = %v", err)
	}
	for _, retention := range []time.Duration{0, -time.Hour} {
		if _, err := New(store, retention, nil, nil); err == nil {
			t.Errorf("retention %v was accepted", retention)
		}
	}
}

func TestSweeperStopsWithItsContext(t *testing.T) {
	sweeper, err := New(&history{}, 24*time.Hour, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := sweeper.Start(ctx); err != nil {
		t.Fatal(err)
	}
}
