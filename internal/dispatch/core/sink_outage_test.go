package core

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// outageStore is a database that is away from down until up: it refuses, or
// with hang it does not answer at all.
type outageStore struct {
	resource.DispatchStore

	mu       sync.Mutex
	down, up time.Time
	hang     bool
	gone     bool // the target was taken over or expired elsewhere
	until    time.Time
	stored   time.Time
}

func (s *outageStore) answer(ctx context.Context) error {
	s.mu.Lock()
	now, down, up, hang, gone := time.Now(), s.down, s.up, s.hang, s.gone
	s.mu.Unlock()
	if gone {
		return resource.ErrOperationFinished
	}
	if now.Before(down) || !now.Before(up) {
		return nil
	}
	if hang {
		<-ctx.Done()
		return ctx.Err()
	}
	return errors.New("connection refused")
}

func (s *outageStore) RenewTargetLease(ctx context.Context, cmd resource.RenewTargetLeaseCommand) error {
	if err := s.answer(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.until = cmd.LeaseUntil
	return nil
}

func (s *outageStore) UpdateOperationTarget(ctx context.Context, _ resource.UpdateOperationTargetCommand) error {
	if err := s.answer(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stored = time.Now()
	return nil
}

func (s *outageStore) CompleteTargetAttempt(ctx context.Context, _ resource.CompleteTargetAttemptCommand) error {
	return s.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{})
}

func (s *outageStore) state() (until, stored time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.until, s.stored
}

const outageTTL = 2 * time.Minute

func outageSink(ctx context.Context, store *outageStore) *Sink {
	return &Sink{Operations: store, Progress: store, LeaseTTL: outageTTL, Context: ctx,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: NewMetrics(nil)}
}

// outage starts after from now and lasts length.
func outage(from, length time.Duration, hang bool) *outageStore {
	down := time.Now().Add(from)
	return &outageStore{down: down, up: down.Add(length), hang: hang}
}

func TestLeaseSurvivesAShortOutage(t *testing.T) {
	for name, hang := range map[string]bool{"refusing": false, "hanging": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := outage(35*time.Second, time.Minute, hang)
				sink := outageSink(t.Context(), store)
				ctx, release := sink.Lease(resource.OperationKey{ID: "one"}, "host", func() int { return 1 })
				defer release()
				time.Sleep(10 * time.Minute)
				synctest.Wait()
				if ctx.Err() != nil {
					t.Fatal("the work was stopped by an outage shorter than the lease")
				}
				if until, _ := store.state(); !until.After(time.Now()) {
					t.Fatalf("the lease was not renewed after the outage: %s", until)
				}
			})
		})
	}
}

// The work stops before the last stored lease ends, never after.
func TestLeaseStopsTheWorkBeforeItEnds(t *testing.T) {
	for name, hang := range map[string]bool{"refusing": false, "hanging": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := outage(45*time.Second, time.Hour, hang)
				sink := outageSink(t.Context(), store)
				ctx, release := sink.Lease(resource.OperationKey{ID: "one"}, "host", func() int { return 1 })
				defer release()
				<-ctx.Done()
				until, _ := store.state()
				if left := time.Until(until); left <= 0 || left > outageTTL/4 {
					t.Fatalf("stopped %s before the lease ended; want a small margin", left)
				}
			})
		})
	}
}

// A database that never stored a renewal still has the lease of the dispatch,
// which is a little older than this worker.
func TestLeaseWithNoRenewalStopsBeforeTheDispatchLeaseEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		sink := outageSink(t.Context(), outage(0, time.Hour, false))
		ctx, release := sink.Lease(resource.OperationKey{ID: "one"}, "host", func() int { return 1 })
		defer release()
		<-ctx.Done()
		if worked := time.Since(start); worked < outageTTL/2 || worked >= outageTTL*3/4 {
			t.Fatalf("worked for %s of a %s lease", worked, outageTTL)
		}
	})
}

func TestLeaseStopsAtOnceWhenTheTargetIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		sink := outageSink(t.Context(), &outageStore{gone: true})
		ctx, release := sink.Lease(resource.OperationKey{ID: "one"}, "host", func() int { return 1 })
		defer release()
		<-ctx.Done()
		if worked := time.Since(start); worked != outageTTL/4 {
			t.Fatalf("stopped after %s, want the first renewal", worked)
		}
	})
}

func TestResultIsKeptThroughAnOutage(t *testing.T) {
	for name, hang := range map[string]bool{"refusing": false, "hanging": true} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				store := outage(40*time.Second, 30*time.Second, hang)
				sink := outageSink(t.Context(), store)
				key := resource.OperationKey{ID: "one"}
				_, release := sink.Lease(key, "host", func() int { return 1 })
				defer release()
				time.Sleep(45 * time.Second) // the command ends during the outage
				sink.Complete(context.Background(), key, "host", resource.TargetSucceeded, nil)
				if _, stored := store.state(); stored.IsZero() {
					t.Fatal("the result was lost")
				}
			})
		})
	}
}

func TestResultIsGivenUpWhenTheLeaseEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		sink := outageSink(t.Context(), outage(0, time.Hour, false))
		sink.Complete(context.Background(), resource.OperationKey{ID: "one"}, "host", resource.TargetSucceeded, nil)
		if tried := time.Since(start); tried < outageTTL-10*time.Second || tried > outageTTL+10*time.Second {
			t.Fatalf("tried for %s, want the length of the lease", tried)
		}
	})
}

// A stopping process does not wait for the database.
func TestResultDoesNotHoldUpAStop(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		base, stop := context.WithCancel(t.Context())
		stop()
		sink := outageSink(base, outage(0, time.Hour, false))
		sink.Complete(context.Background(), resource.OperationKey{ID: "one"}, "host", resource.TargetSucceeded, nil)
		if tried := time.Since(start); tried > 5*time.Second {
			t.Fatalf("tried for %s while stopping", tried)
		}
	})
}
