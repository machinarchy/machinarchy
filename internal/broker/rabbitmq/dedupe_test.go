package rabbitmq

import (
	"strconv"
	"testing"
	"time"
)

func TestDedupeForgetsKeysAfterTheWindow(t *testing.T) {
	start := time.Now()
	d := newDedupe(time.Minute)
	d.add("first", start)
	d.add("second", start.Add(30*time.Second))

	if !d.has("first", start.Add(time.Minute)) {
		t.Fatal("a key is remembered for the whole window")
	}
	if d.has("first", start.Add(time.Minute+time.Nanosecond)) {
		t.Fatal("the first key was kept past the window")
	}
	if !d.has("second", start.Add(time.Minute+time.Nanosecond)) {
		t.Fatal("a later key expired with an earlier one")
	}
	if d.has("second", start.Add(2*time.Minute)) {
		t.Fatal("the second key was kept past the window")
	}
	if len(d.seen) != 0 || len(d.order) != 0 {
		t.Fatalf("left %d keys and %d queued, want none", len(d.seen), len(d.order))
	}
}

func TestDedupeKeepsTheFirstTimeOfAKey(t *testing.T) {
	start := time.Now()
	d := newDedupe(time.Minute)
	d.add("key", start)
	d.add("key", start.Add(30*time.Second))
	if len(d.order) != 1 {
		t.Fatalf("queued %d entries for one key", len(d.order))
	}
	if d.has("key", start.Add(61*time.Second)) {
		t.Fatal("adding a key again extended its window")
	}
	d.add("key", start.Add(61*time.Second))
	if !d.has("key", start.Add(90*time.Second)) {
		t.Fatal("an expired key cannot be added again")
	}
}

// The cost of one publish's bookkeeping must not grow with the number of
// remembered IDs.
func BenchmarkDedupe(b *testing.B) {
	for _, size := range []int{100, 10_000, 1_000_000} {
		b.Run(strconv.Itoa(size), func(b *testing.B) {
			// One key per tick and a window of size ticks: each round adds
			// one key and expires one, so the map stays at size.
			d := newDedupe(time.Duration(size))
			now := time.Unix(0, 0)
			next := 0
			publish := func() {
				next++
				now = now.Add(1)
				key := strconv.Itoa(next)
				if !d.has(key, now) {
					d.add(key, now)
				}
			}
			for range size {
				publish()
			}
			for b.Loop() {
				publish()
			}
		})
	}
}
