// Package nats is the NATS JetStream adapter of the agent gateway broker and
// the only place that imports nats-io outside tests and deployments; a test
// in the gateway package enforces that.
package nats

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/broker"
)

const (
	streamDuplicateWindow = 15 * time.Minute
	ackWait               = 30 * time.Second
	maxDeliver            = 20
)

// Config configures the adapter. Options carries authentication and TLS.
type Config struct {
	URL            string
	Options        []natsgo.Option
	ConnectTimeout time.Duration
	Logger         *slog.Logger
	// Registerer receives the counter of given up messages; nil registers nothing.
	Registerer prometheus.Registerer
}

// Broker is the NATS adapter.
type Broker struct {
	cfg       Config
	logger    *slog.Logger
	js        jetstream.JetStream
	connected atomic.Bool
	givenUp   prometheus.Counter
}

var _ broker.Broker = (*Broker)(nil)

// New validates cfg.
func New(cfg Config) (*Broker, error) {
	if cfg.URL == "" {
		return nil, errors.New("the NATS bus requires a URL")
	}
	if cfg.ConnectTimeout <= 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	givenUp := prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "agent_delivery",
		Name: "broker_given_up_total", Help: "Commands the broker stopped offering after its maximum number of deliveries.",
		ConstLabels: prometheus.Labels{"engine": "nats"}})
	if cfg.Registerer != nil {
		if err := cfg.Registerer.Register(givenUp); err != nil {
			return nil, fmt.Errorf("register NATS metrics: %w", err)
		}
	}
	return &Broker{cfg: cfg, logger: cfg.Logger.With("component", "agent-gateway"), givenUp: givenUp}, nil
}

// Ready reports whether the connection is up and the stream provisioned.
func (b *Broker) Ready() bool { return b.connected.Load() && b.js != nil }

// Serve connects to NATS, provisions the command stream and waits until ctx
// ends; it then drains the connection.
func (b *Broker) Serve(ctx context.Context) error {
	options := append([]natsgo.Option{natsgo.Name("machinarchy-agent-gateway"), natsgo.Timeout(b.cfg.ConnectTimeout),
		natsgo.MaxReconnects(-1),
		natsgo.DisconnectErrHandler(func(_ *natsgo.Conn, err error) {
			b.connected.Store(false)
			b.logger.Warn("agent gateway disconnected from NATS", "error", err)
		}),
		natsgo.ReconnectHandler(func(*natsgo.Conn) {
			b.connected.Store(true)
			b.logger.Info("agent gateway reconnected to NATS")
		}),
		// Keep replies to the controller (JetStream API answers included) out
		// of the _INBOX namespace that enrolling agents may read.
		natsgo.CustomInboxPrefix(agentv1.ControllerInboxPrefix)}, b.cfg.Options...)
	nc, err := natsgo.Connect(b.cfg.URL, options...)
	if err != nil {
		return fmt.Errorf("connect agent gateway to NATS: %w", err)
	}
	if b.js, err = jetstream.New(nc); err != nil {
		nc.Close()
		return fmt.Errorf("open JetStream: %w", err)
	}
	setupCtx, cancel := context.WithTimeout(ctx, b.cfg.ConnectTimeout)
	_, err = b.js.CreateOrUpdateStream(setupCtx, jetstream.StreamConfig{
		Name: agentv1.CommandStream, Subjects: []string{agentv1.SubjectAllCommands}, Storage: jetstream.FileStorage,
		MaxAge: 24 * time.Hour, Duplicates: streamDuplicateWindow,
	})
	cancel()
	if err != nil {
		nc.Close()
		return fmt.Errorf("provision agent command stream: %w", err)
	}
	b.connected.Store(true)
	b.logger.Info("agent gateway serving", "nats_url", nc.ConnectedUrlRedacted())

	<-ctx.Done()
	b.connected.Store(false)
	if err := nc.Drain(); err != nil {
		b.logger.Warn("drain agent gateway connection", "error", err)
		nc.Close()
	}
	return nil
}

// EnsureAgent creates the agent's durable pull consumer (M-6).
func (b *Broker) EnsureAgent(ctx context.Context, agentID string) error {
	if !b.Ready() { // before b.js is read: Serve sets it while the bus starts
		return broker.ErrUnavailable
	}
	subject, err := agentv1.CommandSubject(agentID)
	if err != nil {
		return err
	}
	name, err := agentv1.CommandConsumer(agentID)
	if err != nil {
		return err
	}
	// One unacknowledged command at a time, across every controller that
	// pulls: the next one cannot overtake it.
	_, err = b.js.CreateOrUpdateConsumer(ctx, agentv1.CommandStream, jetstream.ConsumerConfig{
		Durable: name, FilterSubject: subject, AckPolicy: jetstream.AckExplicitPolicy,
		AckWait: ackWait, MaxDeliver: maxDeliver, MaxAckPending: 1, DeliverPolicy: jetstream.DeliverAllPolicy,
	})
	return err
}

// Next pulls one command from the agent's durable consumer.
func (b *Broker) Next(ctx context.Context, agentID string, wait time.Duration) (broker.Delivery, bool, error) {
	if !b.Ready() {
		return broker.Delivery{}, false, broker.ErrUnavailable
	}
	name, err := agentv1.CommandConsumer(agentID)
	if err != nil {
		return broker.Delivery{}, false, err
	}
	consumer, err := b.js.Consumer(ctx, agentv1.CommandStream, name)
	if err != nil {
		return broker.Delivery{}, false, err
	}
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(wait))
	if err != nil {
		return broker.Delivery{}, false, err
	}
	for msg := range batch.Messages() {
		settle := func(settle func() error, what string) func() {
			return func() {
				if err := settle(); err != nil {
					b.logger.Warn("settle agent command", "action", what, "error", err)
				}
			}
		}
		// The server reports a refused acknowledgement only by not confirming
		// it, and it holds back the agent's next command: wait, so it is seen.
		ack := func() error { //nolint:contextcheck // the ack outlives the Next call
			ctx, cancel := context.WithTimeout(context.Background(), b.cfg.ConnectTimeout)
			defer cancel()
			return msg.DoubleAck(ctx)
		}
		// The relay does not publish the command again, so without this one it
		// ends as expired.
		nack := func() error {
			if meta, err := msg.Metadata(); err == nil && meta.NumDelivered >= maxDeliver {
				b.givenUp.Inc()
				b.logger.Warn("NATS gave up on an agent command", "agent_id", agentID,
					"command_id", msg.Headers().Get(jetstream.MsgIDHeader), "deliveries", meta.NumDelivered)
			}
			return msg.Nak()
		}
		return broker.Delivery{Payload: msg.Data(), Ack: settle(ack, "ack"), Nack: settle(nack, "nack")}, true, nil
	}
	return broker.Delivery{}, false, batch.Error()
}

// Publish stores payload on the agent's subject with Nats-Msg-Id = msgID and
// returns after the PubAck; publishing the same ID again within the duplicate
// window is ignored by JetStream (ADR-057, M-7).
func (b *Broker) Publish(ctx context.Context, agentID, msgID string, payload []byte) error {
	if !b.Ready() {
		return broker.ErrUnavailable
	}
	subject, err := agentv1.CommandSubject(agentID)
	if err != nil {
		return err
	}
	_, err = b.js.Publish(ctx, subject, payload, jetstream.WithMsgID(msgID))
	return err
}
