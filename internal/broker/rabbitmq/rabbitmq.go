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
	"net"
	"strconv"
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
	writeTimeout        = 5 * time.Second
	closeTimeout        = 5 * time.Second
	// maxUnconfirmed is how many messages may wait for the broker's answer
	// before more are refused.
	maxUnconfirmed = 128
)

var errQueueGone = errors.New("the agent's queue is gone")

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
	conn *amqp.Connection // declares and consumes; publishing has its own

	pubMu       sync.Mutex // guards the fields below; never held while waiting for a confirmation
	pub         *amqp.Channel
	returns     chan amqp.Return
	published   uint64
	unconfirmed map[string]*attempt // by correlation ID
	seen        *dedupe             // in-process dedupe: NOT shared between controllers

	ensured    sync.Map // agentID -> struct{}, queues declared on this connection
	declaresMu sync.Mutex
	declares   map[string]*declaration // running, by agentID
}

// attempt is one message sent to the broker. It outlives a Publish call that
// stopped waiting, so that a retry waits for the same answer instead of
// sending a copy.
type attempt struct {
	agentID, key string
	confirm      *amqp.DeferredConfirmation
	returns      chan amqp.Return // of the channel it was sent on
	returned     bool
	settled      bool
	err          error // valid once settled
}

type declaration struct {
	done chan struct{}
	err  error // valid once done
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
	return &Broker{cfg: cfg, logger: cfg.Logger.With("component", "agent-gateway"), seen: newDedupe(cfg.DedupeWindow),
		unconfirmed: map[string]*attempt{}, declares: map[string]*declaration{}}, nil
}

// Ready reports whether the connection is up and the topology declared.
func (b *Broker) Ready() bool { return b.ready.Load() }

func (b *Broker) dial(name string) (*amqp.Connection, error) {
	dial := amqp.DefaultDial(b.cfg.ConnectTimeout)
	return amqp.DialConfig(b.cfg.URL, amqp.Config{
		Dial: func(network, addr string) (net.Conn, error) {
			conn, err := dial(network, addr)
			if err != nil {
				return nil, err
			}
			return writeLimitedConn{conn}, nil
		},
		TLSClientConfig: b.cfg.TLS,
		Properties:      amqp.Table{"connection_name": name},
	})
}

// writeLimitedConn fails a write that the broker does not read in time. The
// client library then drops the connection.
type writeLimitedConn struct{ net.Conn }

func (c writeLimitedConn) Write(p []byte) (int, error) {
	if err := c.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return 0, err
	}
	return c.Conn.Write(p)
}

func (b *Broker) closeConnection(conn *amqp.Connection) {
	if err := conn.CloseDeadline(time.Now().Add(closeTimeout)); err != nil && !errors.Is(err, amqp.ErrClosed) {
		b.logger.Debug("close RabbitMQ connection", "error", err)
	}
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
	conn, err := b.dial("machinarchy-agent-gateway")
	if err != nil {
		return fmt.Errorf("connect agent gateway to RabbitMQ: %w", err)
	}
	defer b.closeConnection(conn)
	// RabbitMQ short of memory or disk stops reading from connections that
	// publish. On a connection of their own, consumers and acknowledgements
	// go on.
	pubConn, err := b.dial("machinarchy-agent-gateway-publish")
	if err != nil {
		return fmt.Errorf("connect agent gateway to RabbitMQ: %w", err)
	}
	defer b.closeConnection(pubConn)
	pub, err := pubConn.Channel()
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
	// Room for every unconfirmed message: the library stops reading from the
	// connection while this is full.
	b.pub, b.returns = pub, pub.NotifyReturn(make(chan amqp.Return, maxUnconfirmed))
	b.pubMu.Unlock()
	b.ensured.Clear()
	closed := conn.NotifyClose(make(chan *amqp.Error, 1))
	pubClosed := pubConn.NotifyClose(make(chan *amqp.Error, 1))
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
	case cause := <-pubClosed:
		b.logger.Warn("RabbitMQ publish connection closed", "cause", cause)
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
// The client library cannot stop a declaration, so when ctx ends first it
// goes on alone, and later calls for the agent wait for that one.
func (b *Broker) EnsureAgent(ctx context.Context, agentID string) error {
	name, err := CommandQueue(agentID)
	if err != nil {
		return err
	}
	b.declaresMu.Lock()
	d, running := b.declares[agentID]
	if !running {
		d = &declaration{done: make(chan struct{})}
		b.declares[agentID] = d
		go func() {
			d.err = b.declare(agentID, name)
			b.declaresMu.Lock()
			delete(b.declares, agentID)
			b.declaresMu.Unlock()
			close(d.done)
		}()
	}
	b.declaresMu.Unlock()
	select {
	case <-d.done:
		return d.err
	case <-ctx.Done():
		return fmt.Errorf("declare command queue: %w", ctx.Err())
	}
}

func (b *Broker) declare(agentID, name string) error {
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
// confirmed it, or when ctx ends. The same msgID for the same agent within
// DedupeWindow is stored once (tracked in this process only). When the queue
// is gone it fails, and the next call makes the queue again.
func (b *Broker) Publish(ctx context.Context, agentID, msgID string, payload []byte) error {
	name, err := CommandQueue(agentID)
	if err != nil {
		return err
	}
	if !b.Ready() {
		return broker.ErrUnavailable
	}
	if _, ok := b.ensured.Load(agentID); !ok { // a queue must exist or the broker returns the message
		if err := b.EnsureAgent(ctx, agentID); err != nil {
			return err
		}
	}
	a, err := b.send(ctx, agentID, msgID, name, payload)
	if err != nil || a == nil {
		return err
	}
	select {
	case <-a.confirm.Done():
	case <-ctx.Done():
		return fmt.Errorf("wait for the broker to confirm the command: %w", ctx.Err())
	}
	b.pubMu.Lock()
	defer b.pubMu.Unlock()
	if !a.settled {
		b.settle()
	}
	return a.err
}

// send publishes a message, or finds the attempt that is still waiting for
// its answer. It returns nil for a message the broker already has.
func (b *Broker) send(ctx context.Context, agentID, msgID, name string, payload []byte) (*attempt, error) {
	b.pubMu.Lock()
	defer b.pubMu.Unlock()
	if b.pub == nil {
		return nil, broker.ErrUnavailable
	}
	b.settle()
	now, key := time.Now(), ""
	if msgID != "" {
		key = agentID + "\x00" + msgID
		if b.seen.has(key, now) {
			return nil, nil
		}
		for _, a := range b.unconfirmed {
			if a.key == key {
				return a, nil
			}
		}
	}
	if len(b.unconfirmed) >= maxUnconfirmed {
		return nil, fmt.Errorf("%w: %d messages wait for an answer", broker.ErrUnavailable, len(b.unconfirmed))
	}
	b.published++
	id := strconv.FormatUint(b.published, 10)
	// mandatory: the broker returns a message that has no queue.
	confirm, err := b.pub.PublishWithDeferredConfirmWithContext(ctx, "", name, true, false, amqp.Publishing{
		DeliveryMode: amqp.Persistent, MessageId: msgID, CorrelationId: id, Body: payload, Timestamp: now,
	})
	if err != nil {
		return nil, fmt.Errorf("publish command: %w", err)
	}
	a := &attempt{agentID: agentID, key: key, confirm: confirm, returns: b.returns}
	b.unconfirmed[id] = a
	return a, nil
}

// settle records the result of every attempt that has its answer, also those
// nobody waits for any more. The caller holds pubMu.
func (b *Broker) settle() {
	var answered []string
	for id, a := range b.unconfirmed {
		select {
		case <-a.confirm.Done():
			answered = append(answered, id)
		default:
		}
	}
	// A returned message is also confirmed, but its return arrives first: it
	// is in the channel by now.
	for _, id := range answered {
		b.takeReturns(b.unconfirmed[id].returns)
	}
	for _, id := range answered {
		a := b.unconfirmed[id]
		delete(b.unconfirmed, id)
		a.settled = true
		switch {
		case !a.confirm.Acked():
			a.err = errors.New("broker did not confirm the command")
		case a.returned:
			b.ensured.Delete(a.agentID)
			a.err = errQueueGone
		case a.key != "":
			b.seen.add(a.key, time.Now())
		}
	}
}

func (b *Broker) takeReturns(returns <-chan amqp.Return) {
	for {
		select {
		case r, ok := <-returns:
			if !ok {
				return
			}
			if a := b.unconfirmed[r.CorrelationId]; a != nil {
				a.returned = true
			}
		default:
			return
		}
	}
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
