package agentgateway

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// This file is the delivery bookkeeping every engine shares (ADR-082): the
// engine names the next row, and the gateway reads it, checks that it may
// still be sent, records the send, signs it and records the acknowledgement.

const (
	// A replica refreshes its engine registration every replicaHeartbeat and
	// counts as running for replicaLiveFor after the last one.
	replicaHeartbeat = 10 * time.Second
	replicaLiveFor   = time.Minute
	statsEvery       = 5 * time.Second
)

// Delivery is one signed command for a stream. Ack records that the agent
// accepted it; Nack offers it again.
type Delivery struct {
	// CommandID is the ID inside Payload; only an acknowledgement naming it counts.
	CommandID string
	Payload   []byte
	Ack       func()
	Nack      func()
}

type deliveryMetrics struct {
	engine        string
	queued        *prometheus.GaugeVec
	oldest        *prometheus.GaugeVec
	sends         *prometheus.CounterVec
	undeliverable *prometheus.CounterVec
	claimWait     *prometheus.HistogramVec
}

func newDeliveryMetrics(engine string) deliveryMetrics {
	opts := func(name, help string) prometheus.Opts {
		return prometheus.Opts{Namespace: "machinarchy", Subsystem: "agent_delivery", Name: name, Help: help}
	}
	labels := []string{"engine", "kind"}
	return deliveryMetrics{engine: engine,
		queued: prometheus.NewGaugeVec(prometheus.GaugeOpts(opts("queued", "Agent commands not yet delivered.")), labels),
		oldest: prometheus.NewGaugeVec(prometheus.GaugeOpts(opts("oldest_seconds",
			"Age of the oldest undelivered command of an agent with a live lease.")), labels),
		sends: prometheus.NewCounterVec(prometheus.CounterOpts(opts("sends_total", "Commands sent to agent streams.")), labels),
		undeliverable: prometheus.NewCounterVec(prometheus.CounterOpts(opts("undeliverable_total",
			"Commands given up after the maximum number of sends.")), labels),
		claimWait: prometheus.NewHistogramVec(prometheus.HistogramOpts{Namespace: "machinarchy", Subsystem: "agent_delivery",
			Name: "claim_wait_seconds", Help: "Time from queueing a command to its first send.",
			Buckets: []float64{0.05, 0.1, 0.25, 0.5, 1, 2, 5, 15, 60, 300}}, labels),
	}
}

func (m deliveryMetrics) collectors() []prometheus.Collector {
	return []prometheus.Collector{m.queued, m.oldest, m.sends, m.undeliverable, m.claimWait}
}

// kindOf is the bounded metric label of a command type (ADR-044).
func kindOf(t resource.AgentCommandType) string {
	if t == resource.AgentCommandResultAck {
		return "ack"
	}
	return "command"
}

// CountUndeliverable records a command given up after its last send.
func (g *Gateway) CountUndeliverable(t resource.AgentCommandType) {
	g.metrics.delivery.undeliverable.WithLabelValues(g.metrics.delivery.engine, kindOf(t)).Inc()
}

// NextCommand returns the agent's next command, signed, waiting up to wait.
// false means there is none to send now. After a command could not be prepared
// the agent's queue pauses, whichever engine delivers it, and the ones behind
// that command do not overtake it. With the database engine a cancel may.
func (g *Gateway) NextCommand(ctx context.Context, agentID string, wait time.Duration) (Delivery, bool, error) {
	if paused := g.pauses.remaining(agentID, time.Now()); paused > 0 {
		waitFor(ctx, min(paused, wait))
		return Delivery{}, false, nil
	}
	item, ok, err := g.cfg.Delivery.Next(ctx, agentID, wait)
	if err != nil || !ok {
		return Delivery{}, false, err
	}
	prepared := false
	defer func() {
		if !prepared { // a panic, which the transport survives: free the command
			item.Nack()
		}
	}()
	command, payload, err := g.prepare(ctx, agentID, item.ID)
	prepared = true
	switch {
	case errors.Is(err, errNotSendable):
		g.pauses.settled(agentID, item.ID)
		item.Ack() // never to be sent; the dispatcher settles the row
		return Delivery{}, false, nil
	case err != nil:
		if ctx.Err() == nil { // else the stream ended, which says nothing about the command
			retryIn := g.pauses.failed(agentID, item.ID, command.ExpiresAt, time.Now())
			g.logger.Warn("prepare agent command failed", "agent_id", agentID, "command_id", item.ID,
				"retry_in", retryIn.String(), "error", err)
		}
		item.Nack()
		return Delivery{}, false, nil
	}
	g.pauses.settled(agentID, item.ID)
	return Delivery{CommandID: item.ID, Payload: payload, Nack: item.Nack, Ack: func() { //nolint:contextcheck // the ack outlives the stream
		// The stream may have ended by now; the acknowledgement still counts.
		ackCtx, cancel := context.WithTimeout(context.Background(), g.cfg.ConnectTimeout)
		defer cancel()
		if err := g.cfg.Commands.MarkAgentCommandDelivered(ackCtx, command, time.Now().UTC()); err != nil {
			g.logger.Warn("record agent command delivery failed", "agent_id", agentID, "command_id", item.ID, "error", err)
			item.Nack() // sent again; the agent's replay ledger drops it
			return
		}
		item.Ack()
	}}, true, nil
}

// errNotSendable marks a row that must not go to the agent.
var errNotSendable = errors.New("agent command must not be sent")

// needsBinding reports whether a command is only for the agent its Host is
// bound to now.
func needsBinding(t resource.AgentCommandType) bool {
	return t == resource.AgentCommandRequest || t == resource.AgentCommandCatalogInstall
}

// prepare checks the row, signs its command and records the send.
func (g *Gateway) prepare(ctx context.Context, agentID, id string) (resource.AgentCommand, []byte, error) {
	row, err := g.cfg.Commands.GetQueuedAgentCommand(ctx, agentID, id)
	if errors.Is(err, resource.ErrAgentCommandNotFound) {
		return row, nil, errNotSendable
	}
	if err != nil {
		return row, nil, err
	}
	if row.AgentID != agentID {
		return row, nil, errNotSendable
	}
	if _, err := g.workingAgent(ctx, agentID); err != nil {
		return row, nil, err
	}
	// A request or a catalog for a replaced or revoked binding is not sent.
	// Cancel commands and catalog removals still go to the agent that may be
	// running the call or holding the catalog.
	if needsBinding(row.Type) {
		current, err := g.cfg.Commands.BindingCurrent(ctx, row)
		if err != nil {
			return row, nil, err
		}
		if !current {
			return row, nil, errNotSendable
		}
	}
	command := agentv1.Command{ProtocolVersion: agentv1.ProtocolVersion, Type: agentv1.CommandType(row.Type), CommandID: row.CommandID,
		AgentID: row.AgentID, OperationID: row.AgentOperationID, IssuedAt: row.CreatedAt, ExpiresAt: row.ExpiresAt}
	if row.Type == resource.AgentCommandCatalogInstall || row.Type == resource.AgentCommandCatalogRemove {
		command.Input = row.Input
	}
	if row.Type == resource.AgentCommandRequest {
		op, err := g.cfg.Commands.GetOperation(ctx, row.WorkspaceID, row.OperationID)
		if err != nil {
			return row, nil, fmt.Errorf("read the command's Operation: %w", err)
		}
		task := op.Spec.Task
		if task.IsCommand() {
			return row, nil, errNotSendable
		}
		input := task.Input
		if g.cfg.Secrets != nil {
			// The signed input binds the values the agent will ask for.
			bound, send, err := g.cfg.Secrets.Input(ctx, op, row.HostID)
			if err != nil {
				return row, nil, fmt.Errorf("bind the command's secrets: %w", err)
			}
			if !send {
				return row, nil, errNotSendable
			}
			input = bound
		}
		command.Capability, command.Input, command.TimeoutMillis = task.Name, input, int64(task.TimeoutSeconds)*1000
		// The task table alone decides; the agent only forwards a privileged
		// command to the Host's root executor service (ADR-075 §4).
		if task.Privileged() {
			command.Privileged, command.HostID = true, string(row.HostID)
		}
	}
	payload, err := agentv1.SealWith(g.signer(), agentv1.KindCommand, &command)
	if err != nil {
		return row, nil, fmt.Errorf("sign agent command: %w", err)
	}
	now := time.Now().UTC()
	send, err := g.cfg.Commands.RecordAgentSend(ctx, row, now)
	if err != nil {
		return row, nil, err
	}
	if !send {
		return row, nil, errNotSendable
	}
	engine, kind := g.metrics.delivery.engine, kindOf(row.Type)
	if row.Sends == 0 {
		g.metrics.delivery.claimWait.WithLabelValues(engine, kind).Observe(max(now.Sub(row.CreatedAt), 0).Seconds())
	}
	g.metrics.delivery.sends.WithLabelValues(engine, kind).Inc()
	g.metrics.commands.WithLabelValues(string(command.Type), "sent").Inc()
	return row, payload, nil
}

// Start registers this replica's delivery engine and runs it until ctx ends.
// It fails while a running replica uses another engine.
func (g *Gateway) Start(ctx context.Context) error {
	if err := g.register(ctx); err != nil {
		return fmt.Errorf("register the agent delivery engine: %w", err)
	}
	defer func() { //nolint:contextcheck // runs after ctx is cancelled
		stopCtx, cancel := context.WithTimeout(context.Background(), g.cfg.ConnectTimeout)
		defer cancel()
		if err := g.cfg.Commands.RemoveDeliveryReplica(stopCtx, g.replica); err != nil {
			g.logger.Warn("forget the agent delivery replica", "error", err)
		}
	}()
	ctx, cancel := context.WithCancel(ctx)
	watched := make(chan struct{})
	go func() { defer close(watched); g.watch(ctx) }()
	defer func() { cancel(); <-watched }()
	return g.cfg.Delivery.Serve(ctx)
}

func (g *Gateway) register(ctx context.Context) error {
	now := time.Now().UTC()
	return g.cfg.Commands.RegisterDeliveryReplica(ctx, g.replica, g.cfg.Delivery.Name(), now, now.Add(-replicaLiveFor))
}

// watch keeps the registration alive and the queue gauges current.
func (g *Gateway) watch(ctx context.Context) {
	heartbeat, stats := time.NewTicker(replicaHeartbeat), time.NewTicker(statsEvery)
	defer heartbeat.Stop()
	defer stats.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			err := g.panics.Catch(ctx, func(ctx context.Context) error {
				g.pauses.forget(time.Now())
				return g.register(ctx)
			})
			if err != nil && ctx.Err() == nil {
				g.logger.Error("refresh the agent delivery registration", "error", err)
			}
		case <-stats.C:
			if err := g.panics.Catch(ctx, g.observeQueue); err != nil && ctx.Err() == nil {
				g.logger.Warn("read the agent command queue", "error", err)
			}
		}
	}
}

func (g *Gateway) observeQueue(ctx context.Context) error {
	commands, acks, err := g.cfg.Commands.AgentQueueStats(ctx, time.Now().UTC())
	if err != nil {
		return err
	}
	for kind, stats := range map[string]resource.AgentQueueStats{"command": commands, "ack": acks} {
		g.metrics.delivery.queued.WithLabelValues(g.metrics.delivery.engine, kind).Set(float64(stats.Queued))
		g.metrics.delivery.oldest.WithLabelValues(g.metrics.delivery.engine, kind).Set(stats.Oldest.Seconds())
	}
	return nil
}

// ReadinessName names the gateway's readiness check.
func (g *Gateway) ReadinessName() string { return "agent-gateway" }

// CheckReadiness reports whether commands can be delivered.
func (g *Gateway) CheckReadiness(context.Context) error {
	if !g.cfg.Delivery.Ready() {
		return delivery.ErrUnavailable
	}
	return nil
}
