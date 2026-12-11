package grpc

import (
	"container/list"
	"sync"

	"golang.org/x/time/rate"
)

// maxLimiters bounds the rate limiters kept in memory.
const maxLimiters = 100000

// limiterCache keeps one rate limiter per key, up to size keys. A new key in a
// full cache evicts only the least recently used one, so many new clients
// cannot reset the limit of the clients that are still calling.
type limiterCache struct {
	size  int
	limit rate.Limit
	burst int

	mu      sync.Mutex
	entries map[string]*list.Element // value: *limiterEntry
	recent  *list.List               // most recently used first
}

type limiterEntry struct {
	key     string
	limiter *rate.Limiter
}

func newLimiterCache(size int, limit rate.Limit, burst int) *limiterCache {
	return &limiterCache{size: size, limit: limit, burst: burst,
		entries: map[string]*list.Element{}, recent: list.New()}
}

// get returns the limiter of key, creating it if needed.
func (c *limiterCache) get(key string) *rate.Limiter {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.entries[key]; ok {
		c.recent.MoveToFront(e)
		return e.Value.(*limiterEntry).limiter
	}
	if c.recent.Len() >= c.size {
		oldest := c.recent.Back()
		delete(c.entries, c.recent.Remove(oldest).(*limiterEntry).key)
	}
	l := rate.NewLimiter(c.limit, c.burst)
	c.entries[key] = c.recent.PushFront(&limiterEntry{key: key, limiter: l})
	return l
}
