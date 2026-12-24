package hostaccess

import (
	"context"
	"sync"
	"sync/atomic"
)

// slotKey marks a context that holds a slot of one connector.
type slotKey struct{ connector *SSHConnector }

// ReserveSlot waits for a free SSH slot, so that a caller can start its time
// limit and sign its request only when it can connect. hold returns a context
// under which RunExecutor uses this slot; release frees it. One slot serves one
// command at a time. A context that already holds a slot gets no second one.
func (c *SSHConnector) ReserveSlot(ctx context.Context) (hold func(context.Context) context.Context, release func(), err error) {
	if c.holdsSlot(ctx) {
		return func(parent context.Context) context.Context { return parent }, func() {}, nil
	}
	if err := c.acquire(ctx); err != nil {
		return nil, nil, err
	}
	held := &atomic.Bool{}
	held.Store(true)
	release = sync.OnceFunc(func() {
		held.Store(false)
		c.release()
	})
	hold = func(parent context.Context) context.Context { return context.WithValue(parent, slotKey{c}, held) }
	return hold, release, nil
}

func (c *SSHConnector) holdsSlot(ctx context.Context) bool {
	held, ok := ctx.Value(slotKey{c}).(*atomic.Bool)
	return ok && held.Load()
}
