package grpc

import (
	"strconv"
	"sync"
	"testing"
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
