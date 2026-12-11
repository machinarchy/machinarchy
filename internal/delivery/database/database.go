// Package database delivers agent commands straight from their rows
// (ADR-082): a gateway claims the head of the queue of each agent whose stream
// it holds. Wake-ups only lower latency; a periodic query for all connected
// agents finds what they miss.
package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const (
	defaultBackstop = 2 * time.Second
	// connectedFor is how long after its last Next an agent still counts as
	// connected here. A stream asks at least every acknowledgement timeout.
	connectedFor = 2 * resource.AgentAckTimeout
	batch        = 1000
	callTimeout  = 5 * time.Second
)

// Config configures the engine.
type Config struct {
	Rows resource.AgentDeliveryRepository
	// Listen, when set, calls wake with the agent ID of every command another
	// process queued, until ctx ends (PostgreSQL LISTEN).
	Listen func(ctx context.Context, wake func(agentID string))
	// Backstop is how often the rows are polled (default 2 s).
	Backstop time.Duration
	// ClaimTTL is how long a claim lasts (default the acknowledgement
	// timeout).
	ClaimTTL time.Duration
	Logger   *slog.Logger
}

type agent struct {
	wake     chan struct{} // holds one token while the queue may have work
	lastSeen time.Time
}

// Engine implements delivery.Delivery over the command rows.
type Engine struct {
	cfg     Config
	replica string
	logger  *slog.Logger
	serving atomic.Bool
	healthy atomic.Bool

	mu     sync.Mutex
	agents map[string]*agent
}

var _ delivery.Delivery = (*Engine)(nil)

// New builds the engine and has the store wake it for commands queued by this
// process.
func New(cfg Config) (*Engine, error) {
	if cfg.Rows == nil {
		return nil, errors.New("database delivery requires the command store")
	}
	if cfg.Backstop <= 0 {
		cfg.Backstop = defaultBackstop
	}
	if cfg.ClaimTTL <= 0 {
		cfg.ClaimTTL = resource.AgentAckTimeout
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return nil, fmt.Errorf("name the delivery replica: %w", err)
	}
	e := &Engine{cfg: cfg, replica: hex.EncodeToString(raw), logger: cfg.Logger.With("component", "agent-delivery"),
		agents: map[string]*agent{}}
	cfg.Rows.OnAgentCommandQueued(e.wake)
	return e, nil
}

// Name implements delivery.Delivery.
func (e *Engine) Name() string { return delivery.Database }

// Ready implements delivery.Delivery.
func (e *Engine) Ready() bool { return e.serving.Load() && e.healthy.Load() }

// Serve listens and polls until ctx ends.
func (e *Engine) Serve(ctx context.Context) error {
	e.healthy.Store(true)
	e.serving.Store(true)
	defer e.serving.Store(false)
	var wg sync.WaitGroup
	defer wg.Wait()
	if e.cfg.Listen != nil {
		wg.Add(1)
		go func() { defer wg.Done(); e.cfg.Listen(ctx, e.wake) }()
	}
	ticker := time.NewTicker(e.cfg.Backstop)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			e.poll(ctx)
		}
	}
}

// poll wakes every connected agent that has a queued command.
func (e *Engine) poll(ctx context.Context) {
	now := time.Now()
	e.mu.Lock()
	ids := make([]string, 0, len(e.agents))
	for id, a := range e.agents {
		if now.Sub(a.lastSeen) > connectedFor {
			delete(e.agents, id)
			continue
		}
		ids = append(ids, id)
	}
	e.mu.Unlock()
	healthy := true
	for len(ids) > 0 {
		n := min(len(ids), batch)
		queued, err := e.cfg.Rows.AgentsWithQueuedCommands(ctx, ids[:n], now.UTC())
		if err != nil {
			if ctx.Err() == nil {
				e.logger.Warn("poll agent commands failed", "error", err)
			}
			healthy = false
			break
		}
		for _, id := range queued {
			e.wake(id)
		}
		ids = ids[n:]
	}
	e.healthy.Store(healthy)
}

// connected returns the agent's entry, creating it and marking it seen.
func (e *Engine) connected(agentID string) *agent {
	e.mu.Lock()
	defer e.mu.Unlock()
	a := e.agents[agentID]
	if a == nil {
		a = &agent{wake: make(chan struct{}, 1)}
		a.wake <- struct{}{} // a new connection looks at once
		e.agents[agentID] = a
	}
	a.lastSeen = time.Now()
	return a
}

// wake marks a connected agent's queue as worth reading.
func (e *Engine) wake(agentID string) {
	e.mu.Lock()
	a := e.agents[agentID]
	e.mu.Unlock()
	if a == nil {
		return
	}
	select {
	case a.wake <- struct{}{}:
	default:
	}
}

// Provision implements delivery.Delivery: a stream was opened.
func (e *Engine) Provision(_ context.Context, agentID string) error {
	e.connected(agentID)
	e.wake(agentID)
	return nil
}

// Next claims the head of the agent's queue.
func (e *Engine) Next(ctx context.Context, agentID string, wait time.Duration) (delivery.Item, bool, error) {
	if !e.serving.Load() {
		return delivery.Item{}, false, delivery.ErrUnavailable
	}
	a := e.connected(agentID)
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	for {
		select {
		case <-ctx.Done():
			return delivery.Item{}, false, nil
		case <-deadline.C:
			return delivery.Item{}, false, nil
		case <-a.wake:
		}
		now := time.Now().UTC()
		id, ok, err := e.cfg.Rows.ClaimNextAgentCommand(ctx, agentID, e.replica, now, now.Add(e.cfg.ClaimTTL))
		if err != nil {
			e.wake(agentID) // look again on the next call
			return delivery.Item{}, false, err
		}
		if ok {
			return delivery.Item{ID: id, Ack: func() { e.wake(agentID) }, Nack: func() { e.release(agentID, id) }}, true, nil //nolint:contextcheck // the nack outlives the Next call
		}
	}
}

func (e *Engine) release(agentID, id string) {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := e.cfg.Rows.ReleaseAgentClaim(ctx, id, e.replica); err != nil {
		// The claim lapses by itself.
		e.logger.Warn("release agent command claim failed", "error", err)
	}
	e.wake(agentID)
}
