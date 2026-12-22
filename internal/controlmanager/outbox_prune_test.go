package controlmanager

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

type pruneCountingOutbox struct {
	*fakeOutbox
	prunes atomic.Int32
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
	time.Sleep(30 * time.Millisecond)
	elapsed.Store(int64(2 * time.Minute)) // not a day
	deadline := time.After(2 * time.Second)
	for outbox.prunes.Load() == 0 {
		select {
		case <-deadline:
			cancel()
			t.Fatal("no outbox clean-up within 2 minutes of the start")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	<-done
}
