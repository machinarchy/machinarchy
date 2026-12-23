package controlmanager

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/eventing"
)

type pruneCountingOutbox struct {
	*fakeOutbox
	prunes atomic.Int32
	claims atomic.Int32
}

func (o *pruneCountingOutbox) Claim(ctx context.Context, consumer, owner string, now time.Time, lease time.Duration, limit int) ([]eventing.ClaimedEvent, error) {
	o.claims.Add(1)
	return o.fakeOutbox.Claim(ctx, consumer, owner, now, lease, limit)
}

func (o *pruneCountingOutbox) Prune(context.Context, time.Time) (int64, error) {
	o.prunes.Add(1)
	return 0, nil
}

// A server that is restarted more often than daily must still clean up its
// outbox: the first pass runs soon after the start, not 24 h later.
func TestDispatchLoopPrunesSoonAfterStart(t *testing.T) {
	outbox := &pruneCountingOutbox{fakeOutbox: &fakeOutbox{}}
	engine := newTestEngine(t, &fakeHostKeys{}, outbox.fakeOutbox, 1)
	engine.deps.Outbox = outbox
	engine.cfg.OutboxPollInterval = 5 * time.Millisecond
	base := time.Now()
	var elapsed atomic.Int64
	engine.now = func() time.Time { return base.Add(time.Duration(elapsed.Load())) }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { engine.dispatchLoop(ctx); close(done) }()
	waitFor := func(counter *atomic.Int32, what string) {
		t.Helper()
		deadline := time.After(10 * time.Second)
		for counter.Load() == 0 {
			select {
			case <-deadline:
				cancel()
				t.Fatal(what)
			case <-time.After(5 * time.Millisecond):
			}
		}
	}
	// The loop reads its start time before its first claim.
	waitFor(&outbox.claims, "the dispatch loop did not start")
	elapsed.Store(int64(2 * time.Minute)) // not a day
	waitFor(&outbox.prunes, "no outbox clean-up within 2 minutes of the start")
	cancel()
	<-done
}
