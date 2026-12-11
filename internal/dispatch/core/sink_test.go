package core

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// stateStore answers GetOperationState and counts the reads per Operation.
type stateStore struct {
	resource.DispatchStore

	mu    sync.Mutex
	state resource.OperationState
	err   error
	hang  bool
	reads map[resource.ID]int
}

func (s *stateStore) GetOperationState(ctx context.Context, _ domain.WorkspaceID, id resource.ID) (resource.OperationState, error) {
	s.mu.Lock()
	if s.reads == nil {
		s.reads = map[resource.ID]int{}
	}
	s.reads[id]++
	state, err, hang := s.state, s.err, s.hang
	s.mu.Unlock()
	if hang {
		<-ctx.Done()
		return "", ctx.Err()
	}
	return state, err
}

func (s *stateStore) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *stateStore) count(id resource.ID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads[id]
}

// watch subscribes to one Operation; cancelled is closed if it is told to
// cancel, returned once WatchCancellation returns.
func watch(ctx context.Context, sink *Sink, id resource.ID) (cancelled, returned chan struct{}) {
	cancelled, returned = make(chan struct{}), make(chan struct{})
	go func() {
		defer close(returned)
		sink.WatchCancellation(ctx, resource.OperationKey{ID: id}, func() { close(cancelled) })
	}()
	return cancelled, returned
}

func closed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// pass lets n poll ticks happen and everything they wake settle.
func pass(n int) {
	time.Sleep(time.Duration(n) * cancelPollEvery)
	synctest.Wait()
}

// synctest.Test fails if a watcher or poller goroutine is still blocked when
// the function returns.
func TestWatchCancellationReadsPerOperation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &stateStore{}
		sink := &Sink{Operations: store}
		ctx, stop := context.WithCancel(t.Context())
		var cancelled []chan struct{}
		for range 50 {
			c, _ := watch(ctx, sink, "one")
			cancelled = append(cancelled, c)
		}
		c, _ := watch(ctx, sink, "two")
		cancelled = append(cancelled, c)
		synctest.Wait()

		pass(4)
		if one, two := store.count("one"), store.count("two"); one != 4 || two != 4 {
			t.Fatalf("reads = %d and %d, want 4 for each Operation", one, two)
		}

		store.set(func() { store.state = resource.OperationCancelRequested })
		pass(1)
		for i, c := range cancelled {
			if !closed(c) {
				t.Fatalf("subscriber %d was not cancelled", i)
			}
		}

		late, _ := watch(ctx, sink, "one")
		pass(1)
		if !closed(late) {
			t.Fatal("a subscriber that joined after the request was not cancelled")
		}
		stop()
		synctest.Wait()
		if len(sink.watches) != 0 {
			t.Fatalf("%d watches left", len(sink.watches))
		}
	})
}

func TestWatchCancellationSubscriberLeaves(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &stateStore{}
		sink := &Sink{Operations: store}
		// The first subscriber starts the poller, then leaves.
		firstCtx, leaveFirst := context.WithCancel(t.Context())
		first, firstReturned := watch(firstCtx, sink, "one")
		synctest.Wait()
		secondCtx, leaveSecond := context.WithCancel(t.Context())
		second, secondReturned := watch(secondCtx, sink, "one")
		synctest.Wait()

		leaveFirst()
		pass(2)
		if !closed(firstReturned) || closed(secondReturned) || closed(first) || closed(second) {
			t.Fatal("only the subscriber that left should return, uncancelled")
		}
		if got := store.count("one"); got != 2 {
			t.Fatalf("reads = %d, want 2", got)
		}

		leaveSecond()
		pass(4)
		if !closed(secondReturned) || closed(second) {
			t.Fatal("the last subscriber should return uncancelled")
		}
		if got := store.count("one"); got != 2 {
			t.Fatalf("reads = %d after the last left, want 2", got)
		}
	})
}

func TestWatchCancellationRetriesFailedReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &stateStore{state: resource.OperationCancelRequested, err: errors.New("database down")}
		sink := &Sink{Operations: store}
		ctx, stop := context.WithCancel(t.Context())
		defer stop()
		cancelled, _ := watch(ctx, sink, "one")
		synctest.Wait()

		pass(3)
		if closed(cancelled) || store.count("one") != 3 {
			t.Fatalf("cancelled on a failed read, or reads = %d, want 3", store.count("one"))
		}

		// A read that never answers is abandoned and tried again.
		store.set(func() { store.err, store.hang = nil, true })
		pass(2)
		store.set(func() { store.hang = false })
		time.Sleep(cancelReadTimeout + cancelPollEvery)
		synctest.Wait()
		if !closed(cancelled) {
			t.Fatal("not cancelled once reads recovered")
		}
	})
}
