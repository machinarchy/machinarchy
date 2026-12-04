// Package rabbitmq is the RabbitMQ (AMQP 0-9-1) adapter of the agent gateway
// broker, and the only place that may import rabbitmq/amqp091-go; a test
// enforces that. One durable classic queue per agent (default exchange,
// routing key = queue name) holds its messages.
package rabbitmq

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/broker"
)

const (
	defaultAckWait      = 30 * time.Second
	defaultDedupeWindow = 15 * time.Minute
	reconnectDelay      = 2 * time.Second
)

// Config configures the adapter.
type Config struct {
	// URL is an amqp:// or amqps:// URL; credentials may be in it.
	URL string
	// TLS is used for amqps. Nil means the system roots; verification is
	// never disabled here.
	TLS *tls.Config
	// AckWait is how long an unacknowledged command stays with its consumer
	// before it is returned to the queue. Default 30s.
	AckWait time.Duration
	// DedupeWindow is how long a message ID is remembered. Default 15m.
	DedupeWindow   time.Duration
	ConnectTimeout time.Duration
	Logger         *slog.Logger
}

// Broker is the RabbitMQ adapter.
type Broker struct {
	cfg    Config
	logger *slog.Logger
	ready  atomic.Bool

	mu   sync.RWMutex
	conn *amqp.Connection

	pubMu    sync.Mutex // serialises publishes on the confirm channel
	pub      *amqp.Channel
	confirms chan amqp.Confirmation
	seen     map[string]time.Time // in-process dedupe: NOT shared between controllers
	ensured  sync.Map             // agentID -> struct{}, queues declared on this connection
}

var _ broker.Broker = (*Broker)(nil)

// CommandQueue returns the queue name of an agent's commands.
func CommandQueue(agentID string) (string, error) {
	if _, err := agentv1.CommandSubject(agentID); err != nil { // validates the ID
		return "", err
	}
	return "machinarchy.agent." + agentID + ".commands", nil
}

// New validates cfg.
func New(cfg Config) (*Broker, error) {
	if cfg.URL == "" {
		return nil, errors.New("the RabbitMQ bus requires a URL")
	}
	if cfg.AckWait <= 0 {
		cfg.AckWait = defaultAckWait
	}
	if cfg.DedupeWindow <= 0 {
		cfg.DedupeWindow = defaultDedupeWindow
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	return &Broker{cfg: cfg, logger: cfg.Logger.With("component", "agent-gateway"), seen: map[string]time.Time{}}, nil
}

// Ready reports whether the connection is up and the topology declared.
func (b *Broker) Ready() bool { return b.ready.Load() }

func (b *Broker) dial() (*amqp.Connection, error) {
	return amqp.DialConfig(b.cfg.URL, amqp.Config{
		Dial: amqp.DefaultDial(b.cfg.ConnectTimeout), TLSClientConfig: b.cfg.TLS,
		Properties: amqp.Table{"connection_name": "machinarchy-agent-gateway"},
	})
}

// Serve connects and stays connected until ctx ends. A lost connection is
// re-established; only the first connection failing is an error.
func (b *Broker) Serve(ctx context.Context) error {
	err := b.session(ctx)
	for err == nil && ctx.Err() == nil {
		b.logger.Warn("agent gateway lost RabbitMQ, reconnecting")
		select {
		case <-ctx.Done():
		case <-time.After(reconnectDelay):
		}
		if ctx.Err() == nil {
			if err = b.session(ctx); err != nil {
				b.logger.Warn("agent gateway reconnect to RabbitMQ failed", "error", err)
				err = nil
			}
		}
	}
	return err
}

// session runs one connection until it drops or ctx ends (nil); a setup
// failure is returned.
func (b *Broker) session(ctx context.Context) error {
	conn, err := b.dial()
	if err != nil {
		return fmt.Errorf("connect agent gateway to RabbitMQ: %w", err)
	}
	defer func() { _ = conn.Close() }()
	pub, err := conn.Channel()
	if err != nil {
		return fmt.Errorf("open publish channel: %w", err)
	}
	if err := pub.Confirm(false); err != nil {
		return fmt.Errorf("enable publisher confirms: %w", err)
	}

	b.mu.Lock()
	b.conn = conn
	b.mu.Unlock()
	b.pubMu.Lock()
	b.pub, b.confirms = pub, pub.NotifyPublish(make(chan amqp.Confirmation, 1))
	b.pubMu.Unlock()
	b.ensured.Clear()
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	b.ready.Store(true)
	b.logger.Info("agent gateway serving", "broker", "rabbitmq")
	defer func() {
		b.ready.Store(false)
		b.mu.Lock()
		b.conn = nil
		b.mu.Unlock()
	}()

	select {
	case <-ctx.Done():
	case cause := <-closed: // the reconnect loop handles a dropped connection
		b.logger.Warn("RabbitMQ connection closed", "cause", cause)
	}
	return nil
}

func (b *Broker) connection() (*amqp.Connection, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	if b.conn == nil || b.conn.IsClosed() {
		return nil, broker.ErrUnavailable
	}
	return b.conn, nil
}

// EnsureAgent declares the agent's durable command queue. It is idempotent.
func (b *Broker) EnsureAgent(_ context.Context, agentID string) error {
	name, err := CommandQueue(agentID)
	if err != nil {
		return err
	}
	conn, err := b.connection()
	if err != nil {
		return err
	}
	ch, err := conn.Channel()
	if err != nil {
		return err
	}
	defer func() { _ = ch.Close() }()
	// A single active consumer, with prefetch 1, keeps one command in flight
	// per agent across every controller, so the next cannot overtake it.
	if _, err := ch.QueueDeclare(name, true, false, false, false, amqp.Table{"x-single-active-consumer": true}); err != nil {
		return fmt.Errorf("declare command queue: %w", err)
	}
	b.ensured.Store(agentID, struct{}{})
	return nil
}

// Publish stores payload in the agent's queue and returns after the broker
// confirmed it. The same msgID for the same agent within DedupeWindow is
// stored once (tracked in this process only).
func (b *Broker) Publish(ctx context.Context, agentID, msgID string, payload []byte) error {
	name, err := CommandQueue(agentID)
	if err != nil {
		return err
	}
	if !b.Ready() {
		return broker.ErrUnavailable
	}
	if _, ok := b.ensured.Load(agentID); !ok { // a queue must exist or the broker drops the message
		if err := b.EnsureAgent(ctx, agentID); err != nil {
			return err
		}
	}
	b.pubMu.Lock()
	defer b.pubMu.Unlock()
	if b.pub == nil {
		return broker.ErrUnavailable
	}
	now := time.Now()
	key := agentID + "\x00" + msgID
	for k, at := range b.seen {
		if now.Sub(at) > b.cfg.DedupeWindow {
			delete(b.seen, k)
		}
	}
	if msgID != "" {
		if _, dup := b.seen[key]; dup {
			return nil
		}
	}
	if err := b.pub.PublishWithContext(ctx, "", name, false, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, MessageId: msgID, Body: payload, Timestamp: now,
	}); err != nil {
		return fmt.Errorf("publish command: %w", err)
	}
	select {
	case c, ok := <-b.confirms:
		if !ok || !c.Ack {
			return errors.New("broker did not confirm the command")
		}
	case <-ctx.Done():
		return ctx.Err()
	}
	if msgID != "" {
		b.seen[key] = now
	}
	return nil
}

// Next returns the agent's next command, waiting up to wait for it. Each
// delivery has its own channel and consumer: acknowledging or rejecting it
// closes them, and so does AckWait, which makes the broker return an
// unacknowledged command to the queue.
func (b *Broker) Next(ctx context.Context, agentID string, wait time.Duration) (broker.Delivery, bool, error) {
	name, err := CommandQueue(agentID)
	if err != nil {
		return broker.Delivery{}, false, err
	}
	conn, err := b.connection()
	if err != nil {
		return broker.Delivery{}, false, err
	}
	ch, err := conn.Channel()
	if err != nil {
		return broker.Delivery{}, false, err
	}
	fail := func(err error) (broker.Delivery, bool, error) {
		_ = ch.Close() // returns a command received but not handed out
		return broker.Delivery{}, false, err
	}
	if err := ch.Qos(1, 0, false); err != nil {
		return fail(err)
	}
	messages, err := ch.ConsumeWithContext(ctx, name, "", false, false, false, false, nil)
	if err != nil {
		return fail(err)
	}
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case msg, ok := <-messages:
		if !ok {
			return fail(broker.ErrUnavailable)
		}
		return b.delivery(ch, msg), true, nil
	case <-timer.C:
		return fail(nil)
	case <-ctx.Done():
		return fail(ctx.Err())
	}
}

func (b *Broker) delivery(ch *amqp.Channel, msg amqp.Delivery) broker.Delivery {
	var once sync.Once
	timer := time.AfterFunc(b.cfg.AckWait, func() { once.Do(func() { _ = ch.Close() }) })
	settle := func(what string, op func() error) func() {
		return func() {
			once.Do(func() {
				timer.Stop()
				if err := op(); err != nil {
					b.logger.Warn("settle agent command", "action", what, "error", err)
				}
				_ = ch.Close() // returns anything still unacknowledged
			})
		}
	}
	return broker.Delivery{
		Payload: msg.Body,
		Ack:     settle("ack", func() error { return msg.Ack(false) }),
		Nack:    settle("nack", func() error { return msg.Nack(false, true) }),
	}
}
