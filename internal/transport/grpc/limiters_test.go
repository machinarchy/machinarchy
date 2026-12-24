package grpc

import (
	"context"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestLimiterCacheOverflowEvictsOnlyTheLeastRecentlyUsed(t *testing.T) {
	c := newLimiterCache(3, 1, 1)
	a, b, d := c.get("a"), c.get("b"), c.get("d")
	if !a.Allow() || a.Allow() {
		t.Fatal("burst of 1 must allow exactly one call")
	}
	c.get("a") // b is now the least recently used

	c.get("e")

	if len(c.entries) != 3 || c.recent.Len() != 3 {
		t.Fatalf("size = %d/%d, want 3", len(c.entries), c.recent.Len())
	}
	if c.get("a") != a || c.get("d") != d {
		t.Fatal("overflow dropped a limiter that was not the oldest")
	}
	if a.Allow() {
		t.Fatal("overflow forgave an exhausted client")
	}
	if c.get("b") == b {
		t.Fatal("the least recently used limiter was not evicted")
	}
}

func TestLimiterCacheStaysBoundedUnderConcurrentUse(t *testing.T) {
	c := newLimiterCache(10, 1, 1)
	var wg sync.WaitGroup
	for w := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range 200 {
				c.get(strconv.Itoa(w * i % 37)).Allow()
			}
		}()
	}
	wg.Wait()
	if len(c.entries) > 10 || len(c.entries) != c.recent.Len() {
		t.Fatalf("size = %d/%d, want at most 10", len(c.entries), c.recent.Len())
	}
}

func TestQuotaGivesAFreedPlaceToTheFirstWaiterThatMayHaveIt(t *testing.T) {
	q := newQuota(2, 1)
	releaseA, _, _ := q.acquire("a")
	releaseB, _, _ := q.acquire("b")
	got := make(chan string)
	wait := func(ctx context.Context, name, key string) {
		q.mu.Lock()
		before := len(q.waiting)
		q.mu.Unlock()
		go func() {
			if _, err := q.wait(ctx, key); err != nil {
				name += " gave up"
			}
			got <- name
		}()
		for queued := before; queued == before; time.Sleep(time.Millisecond) {
			q.mu.Lock()
			queued = len(q.waiting)
			q.mu.Unlock()
		}
	}
	wait(t.Context(), "a2", "a")
	gone, cancel := context.WithCancel(t.Context())
	wait(gone, "c1", "c")
	wait(t.Context(), "c2", "c")
	cancel()
	if name := <-got; name != "c1 gave up" {
		t.Fatalf("got %q", name)
	}
	releaseB() // a2 came first, but its address is still full
	if name := <-got; name != "c2" {
		t.Fatalf("the place went to %q", name)
	}
	releaseA()
	if name := <-got; name != "a2" {
		t.Fatalf("the place went to %q", name)
	}
	if q.total != 2 || len(q.waiting) != 0 {
		t.Fatalf("total = %d, waiting = %d", q.total, len(q.waiting))
	}
}

func TestQuotaLosesNoPlaceWhenWaitersGiveUp(t *testing.T) {
	q := newQuota(2, 1)
	var wg sync.WaitGroup
	for w := range 16 {
		wg.Go(func() {
			for i := range 200 {
				ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%5)*10*time.Microsecond)
				if release, err := q.wait(ctx, strconv.Itoa(w%3)); err == nil {
					release()
				}
				cancel()
			}
		})
	}
	wg.Wait()
	if q.total != 0 || len(q.keys) != 0 || len(q.waiting) != 0 {
		t.Fatalf("total = %d, keys = %v, waiting = %d", q.total, q.keys, len(q.waiting))
	}
}
