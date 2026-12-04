// Package delivery is the port between the agent gateway and the engines that
// tell it which queued command to send to an agent next (ADR-082). The command
// rows are the source of truth with every engine: an engine only says which
// row is next, and the gateway reads, checks, signs and records it.
//
// Every engine keeps these guarantees:
//
//   - at-least-once delivery until Ack, with redelivery after Nack or when no
//     answer comes within the acknowledgement timeout;
//   - per-agent ordering;
//   - isolation: an agent's queue never yields another agent's commands;
//   - a durable queue that holds commands while the agent is away.
package delivery

import (
	"context"
	"errors"
	"time"
)

// Engine names. The broker engine is named after its broker.
const Database = "database"

// ErrUnavailable reports that the engine is not serving.
var ErrUnavailable = errors.New("agent command delivery is not available")

// Item names one queued row. Ack says the engine need not offer it again (the
// agent acknowledged it, or it must not be sent); Nack offers it again.
type Item struct {
	ID   string
	Ack  func()
	Nack func()
}

// Delivery is implemented by each engine.
type Delivery interface {
	// Name is the engine: "database", "nats" or "rabbitmq". Every control
	// manager of one installation must report the same.
	Name() string
	// Serve runs wake-ups, or the broker connection and its relay, until ctx
	// ends.
	Serve(ctx context.Context) error
	// Provision prepares delivery for an agent; it is idempotent.
	Provision(ctx context.Context, agentID string) error
	// Next returns the agent's next row, waiting up to wait; false means none
	// is available.
	Next(ctx context.Context, agentID string, wait time.Duration) (Item, bool, error)
	// Ready reports whether commands can be delivered.
	Ready() bool
}
