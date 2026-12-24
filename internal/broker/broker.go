// Package broker is the message bus of the optional broker delivery engine
// (ADR-082, internal/delivery/brokered). Agents never see it: they talk to the
// gateway only, and it carries command IDs, not commands.
//
// Adapters must keep these guarantees, which brokertest checks:
//
//   - at-least-once delivery of a message until the consumer acknowledges it;
//   - per-agent ordering;
//   - redelivery after a negative acknowledgement or an ack timeout;
//   - isolation: an agent's queue never yields another agent's messages;
//   - idempotent publish: the same message ID within the duplicate window is
//     stored once;
//   - a durable per-agent queue that holds messages while the agent is away.
package broker

import (
	"context"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Delivery is one message handed to a consumer. Ack removes it from the
// queue; Nack (or neither, until the ack timeout) redelivers it.
type Delivery struct {
	Payload []byte
	Ack     func()
	Nack    func()
}

// Broker is implemented by each adapter.
type Broker interface {
	// Serve connects, provisions storage and blocks until ctx ends; it then
	// shuts down cleanly. Ready is true while serving.
	Serve(ctx context.Context) error
	// EnsureAgent creates the agent's durable queue. It is idempotent.
	EnsureAgent(ctx context.Context, agentID string) error
	// Publish stores payload in the agent's queue and returns once it is
	// durable, or with an error when ctx ends first. msgID makes the call
	// idempotent.
	Publish(ctx context.Context, agentID, msgID string, payload []byte) error
	// Next returns the agent's next message, waiting up to wait; false means
	// none arrived.
	Next(ctx context.Context, agentID string, wait time.Duration) (Delivery, bool, error)
	// Ready reports whether the bus can accept messages.
	Ready() bool
}

// ErrUnavailable reports that the bus is not connected or not running.
var ErrUnavailable = resource.ErrBrokerUnavailable
