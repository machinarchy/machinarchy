package rabbitmq

import "time"

// dedupe remembers message keys for a window. Keys are also queued in the
// order they were added, so expiring them touches only the expired ones and
// costs the same however many are remembered. It is not safe for concurrent
// use.
type dedupe struct {
	window time.Duration
	seen   map[string]struct{}
	order  []dedupeEntry // oldest first, one per key in seen
}

type dedupeEntry struct {
	key string
	at  time.Time
}

func newDedupe(window time.Duration) *dedupe {
	return &dedupe{window: window, seen: map[string]struct{}{}}
}

// has reports whether key was added within the window before now.
func (d *dedupe) has(key string, now time.Time) bool {
	d.expire(now)
	_, ok := d.seen[key]
	return ok
}

// add remembers key from now on; a key already remembered keeps its first
// time. now must not go backwards between calls.
func (d *dedupe) add(key string, now time.Time) {
	if _, ok := d.seen[key]; ok {
		return
	}
	d.seen[key] = struct{}{}
	d.order = append(d.order, dedupeEntry{key: key, at: now})
}

func (d *dedupe) expire(now time.Time) {
	n := 0
	for n < len(d.order) && now.Sub(d.order[n].at) > d.window {
		delete(d.seen, d.order[n].key)
		d.order[n] = dedupeEntry{} // release the key before the array is reused
		n++
	}
	d.order = d.order[n:]
}
