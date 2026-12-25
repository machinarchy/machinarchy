// Package brokered delivers agent commands through a message broker
// (ADR-082): a relay publishes the ID of each due row to the agent's queue,
// and the gateway of the replica that holds the agent's stream takes it from
// there. The broker never sees a command's content.
package brokered

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/broker"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
	"github.com/prometheus/client_golang/prometheus"
)

const (
	relayEvery        = 250 * time.Millisecond
	relayBatch        = 100
	maxPublishBackoff = 30 * time.Second
	publishLimit      = 5 * time.Second // for one row; the others wait behind it
	maxIDBytes        = 128
)

// Config configures the engine.
type Config struct {
	// Name is the broker engine: "nats" or "rabbitmq".
	Name   string
	Broker broker.Broker
	Rows   resource.AgentDeliveryRepository
	Logger *slog.Logger
}

// Engine implements delivery.Delivery over a broker.
type Engine struct {
	cfg    Config
	logger *slog.Logger
	panics *telemetry.JobPanics
	wake   chan struct{}
}

var _ delivery.Delivery = (*Engine)(nil)

// New builds the engine.
func New(cfg Config) (*Engine, error) {
	if cfg.Name == "" || cfg.Broker == nil || cfg.Rows == nil {
		return nil, errors.New("broker delivery requires a name, a broker and the command store")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	e := &Engine{cfg: cfg, logger: cfg.Logger.With("component", "agent-delivery"), wake: make(chan struct{}, 1)}
	e.panics = telemetry.NewJobPanics(nil, e.logger, "agent-delivery")
	cfg.Rows.OnAgentCommandQueued(func(string) {
		select {
		case e.wake <- struct{}{}:
		default:
		}
	})
	return e, nil
}

// RegisterMetrics exports what the engine counts.
func (e *Engine) RegisterMetrics(registerer prometheus.Registerer) { e.panics.Register(registerer) }

// Name implements delivery.Delivery.
func (e *Engine) Name() string { return e.cfg.Name }

// Ready implements delivery.Delivery.
func (e *Engine) Ready() bool { return e.cfg.Broker.Ready() }

// Provision creates the agent's durable queue.
func (e *Engine) Provision(ctx context.Context, agentID string) error {
	return e.cfg.Broker.EnsureAgent(ctx, agentID)
}

// Next takes the agent's next row ID from the broker.
func (e *Engine) Next(ctx context.Context, agentID string, wait time.Duration) (delivery.Item, bool, error) {
	d, ok, err := e.cfg.Broker.Next(ctx, agentID, wait)
	if err != nil || !ok {
		return delivery.Item{}, false, err
	}
	if len(d.Payload) > maxIDBytes {
		d.Ack() // not a row ID: drop it
		return delivery.Item{}, false, nil
	}
	return delivery.Item{ID: string(d.Payload), Ack: d.Ack, Nack: d.Nack}, true, nil
}

// Serve connects the broker and runs the relay until ctx ends.
func (e *Engine) Serve(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); e.relay(ctx) }()
	err := e.cfg.Broker.Serve(ctx)
	cancel()
	wg.Wait()
	return err
}

// relay publishes due rows. Every replica may run it: the broker drops a
// second publish of the same ID, and the agent's replay ledger drops a
// duplicate command.
func (e *Engine) relay(ctx context.Context) {
	ticker := time.NewTicker(relayEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-e.wake:
		}
		e.tick(ctx)
	}
}

// tick is one pass of the relay. A panic in it is logged and the next tick
// tries again, rather than ending the process.
func (e *Engine) tick(ctx context.Context) {
	if err := e.panics.Catch(ctx, e.publishDue); err != nil && ctx.Err() == nil {
		e.logger.Warn("agent command relay failed", "error", err)
	}
}

func (e *Engine) publishDue(ctx context.Context) error {
	if !e.cfg.Broker.Ready() {
		return nil
	}
	now := time.Now().UTC()
	due, err := e.cfg.Rows.ListDueAgentCommands(ctx, now, relayBatch)
	if err != nil {
		return fmt.Errorf("list agent commands: %w", err)
	}
	failed := map[string]bool{} // agents whose later rows must wait
	for _, c := range due {
		if failed[c.AgentID] {
			continue
		}
		if err := e.publish(ctx, c); err != nil {
			failed[c.AgentID] = true
			backoff := min(time.Duration(1<<min(c.Attempts, 5))*time.Second, maxPublishBackoff)
			if retryErr := e.cfg.Rows.RetryAgentCommand(ctx, c, time.Now().UTC().Add(backoff)); retryErr != nil && ctx.Err() == nil {
				e.logger.Warn("record agent command retry failed", "command_id", c.CommandID, "error", retryErr)
			}
			continue
		}
		if err := e.cfg.Rows.MarkAgentCommandPublished(ctx, c, now); err != nil && !errors.Is(err, resource.ErrAgentCommandNotFound) {
			// Published but not recorded: published again, which the broker
			// deduplicates by ID.
			e.logger.Warn("record agent command publish failed", "command_id", c.CommandID, "error", err)
		}
	}
	return nil
}

func (e *Engine) publish(ctx context.Context, c resource.AgentCommand) error {
	ctx, cancel := context.WithTimeout(ctx, publishLimit)
	defer cancel()
	return e.cfg.Broker.Publish(ctx, c.AgentID, c.CommandID, []byte(c.CommandID))
}
