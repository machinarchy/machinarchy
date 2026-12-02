package middleware

import (
	"sync"
	"time"
)

type dedupeState struct {
	until      time.Time
	suppressed int
}

// windowDedupe admits one occurrence of a key per window in a bounded,
// per-process table.
type windowDedupe[K comparable] struct {
	window time.Duration
	size   int
	// dropWhenFull refuses new keys while every slot is live, which bounds
	// writes per window even when callers choose the keys. Otherwise a live
	// entry is evicted to make room.
	dropWhenFull bool

	mu   sync.Mutex
	seen map[K]*dedupeState
}

func newWindowDedupe[K comparable](window time.Duration, size int, dropWhenFull bool) *windowDedupe[K] {
	return &windowDedupe[K]{window: window, size: size, dropWhenFull: dropWhenFull, seen: map[K]*dedupeState{}}
}

// admit reports whether to write now, and how many identical occurrences were
// dropped since the last one.
func (d *windowDedupe[K]) admit(key K, now time.Time) (int, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if state, ok := d.seen[key]; ok && now.Before(state.until) {
		state.suppressed++
		return 0, false
	} else if ok {
		suppressed := state.suppressed
		state.until, state.suppressed = now.Add(d.window), 0
		return suppressed, true
	}
	if len(d.seen) >= d.size {
		for k, v := range d.seen {
			if !now.Before(v.until) {
				delete(d.seen, k)
			}
		}
		if d.dropWhenFull && len(d.seen) >= d.size {
			return 0, false
		}
		for k := range d.seen {
			if len(d.seen) < d.size {
				break
			}
			delete(d.seen, k)
		}
	}
	d.seen[key] = &dedupeState{until: now.Add(d.window)}
	return 0, true
}
