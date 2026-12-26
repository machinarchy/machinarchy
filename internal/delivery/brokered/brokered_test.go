package brokered

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/broker"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/jobtest"
	"github.com/prometheus/client_golang/prometheus"
)

// relayBroker records publishes; it can panic or refuse first.
type relayBroker struct {
	broker.Broker
	mu        sync.Mutex
	panics    int
	refuse    string // agent whose publishes fail
	blocked   string // agent whose publishes are never answered
	published []string
	payloads  []string
	next      broker.Delivery
	acked     int
}

func (b *relayBroker) Ready() bool { return true }

func (b *relayBroker) Publish(ctx context.Context, agentID, msgID string, payload []byte) error {
	if agentID == b.blocked {
		<-ctx.Done()
		return ctx.Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.panics > 0 {
		b.panics--
		panic("broker bug")
	}
	if agentID == b.refuse {
		return errors.New("broker unavailable")
	}
	b.published = append(b.published, msgID)
	b.payloads = append(b.payloads, string(payload))
	return nil
}

func (b *relayBroker) Next(context.Context, string, time.Duration) (broker.Delivery, bool, error) {
	return b.next, true, nil
}

// relayRows holds pending rows until they are published.
type relayRows struct {
	resource.AgentDeliveryRepository
	mu      sync.Mutex
	pending []resource.AgentCommand
	retried []string
}

func (r *relayRows) OnAgentCommandQueued(func(string)) {}

func (r *relayRows) ListDueAgentCommands(context.Context, time.Time, int) ([]resource.AgentCommand, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.pending), nil
}

func (r *relayRows) MarkAgentCommandPublished(_ context.Context, c resource.AgentCommand, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pending = slices.DeleteFunc(r.pending, func(p resource.AgentCommand) bool { return p.CommandID == c.CommandID })
	return nil
}

func (r *relayRows) RetryAgentCommand(_ context.Context, c resource.AgentCommand, next time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !next.After(time.Now()) {
		return errors.New("retry is not in the future")
	}
	r.retried = append(r.retried, c.CommandID)
	return nil
}

func newEngine(t *testing.T, b *relayBroker, r *relayRows) *Engine {
	t.Helper()
	e, err := New(Config{Name: "nats", Broker: b, Rows: r})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func rows() *relayRows {
	return &relayRows{pending: []resource.AgentCommand{
		{CommandID: "cmd-a1", AgentID: "a"}, {CommandID: "cmd-a2", AgentID: "a"}, {CommandID: "cmd-b1", AgentID: "b"}}}
}

// The broker carries row IDs only, never a command.
func TestRelayPublishesRowIDsInOrder(t *testing.T) {
	b, r := &relayBroker{}, rows()
	newEngine(t, b, r).tick(context.Background())
	want := []string{"cmd-a1", "cmd-a2", "cmd-b1"}
	if !slices.Equal(b.published, want) || !slices.Equal(b.payloads, want) || len(r.pending) != 0 {
		t.Fatalf("published %v, payloads %v, pending %v", b.published, b.payloads, r.pending)
	}
}

// A failed publish holds back that agent's later rows, not other agents'.
func TestRelayRetriesAFailedPublishAndKeepsOrder(t *testing.T) {
	b, r := &relayBroker{refuse: "a"}, rows()
	e := newEngine(t, b, r)
	e.tick(context.Background())
	if !slices.Equal(b.published, []string{"cmd-b1"}) || !slices.Equal(r.retried, []string{"cmd-a1"}) {
		t.Fatalf("published %v, retried %v", b.published, r.retried)
	}
	b.refuse = ""
	e.tick(context.Background())
	if !slices.Equal(b.published, []string{"cmd-b1", "cmd-a1", "cmd-a2"}) {
		t.Fatalf("published after recovery %v", b.published)
	}
}

// A broker that does not answer costs one time limit, and the row is tried
// again later than now, not later than the start of the pass.
func TestRelayDoesNotWaitForeverForTheBroker(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b, r := &relayBroker{blocked: "a"}, rows()
		// Ends only when the relay sets no limit of its own.
		ctx, cancel := context.WithTimeout(t.Context(), time.Hour)
		defer cancel()
		newEngine(t, b, r).tick(ctx)
		if ctx.Err() != nil {
			t.Fatal("the relay waited until the end of the process")
		}
		if !slices.Equal(b.published, []string{"cmd-b1"}) || !slices.Equal(r.retried, []string{"cmd-a1"}) {
			t.Fatalf("published %v, retried %v", b.published, r.retried)
		}
	})
}

func TestRelaySurvivesAPanic(t *testing.T) {
	b, r := &relayBroker{panics: 1}, rows()
	e := newEngine(t, b, r)
	e.tick(context.Background())
	e.tick(context.Background())
	if len(b.published) != 3 {
		t.Fatalf("published %v after a panic", b.published)
	}
}

func TestAPanicInTheRelayDoesNotEndIt(t *testing.T) {
	jobtest.SurvivesPanic(t, "agent-delivery", func(registerer prometheus.Registerer, logger *slog.Logger, work func()) func(context.Context) error {
		e, err := New(Config{Name: "test", Broker: &relayBroker{}, Rows: panickingRows{relayRows: rows(), list: work}, Logger: logger})
		if err != nil {
			t.Fatal(err)
		}
		e.RegisterMetrics(registerer)
		return func(ctx context.Context) error { e.relay(ctx); return nil }
	})
}

type panickingRows struct {
	*relayRows
	list func()
}

func (r panickingRows) ListDueAgentCommands(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	r.list()
	return r.relayRows.ListDueAgentCommands(ctx, now, limit)
}

// A message that cannot be a row ID is dropped, not handed to the gateway.
func TestNextDropsAnOversizedMessage(t *testing.T) {
	b := &relayBroker{}
	b.next = broker.Delivery{Payload: []byte(strings.Repeat("x", maxIDBytes+1)), Ack: func() { b.acked++ }}
	item, ok, err := newEngine(t, b, rows()).Next(context.Background(), "a", time.Millisecond)
	if err != nil || ok || b.acked != 1 {
		t.Fatalf("Next = %+v, %v, %v; acked %d", item, ok, err, b.acked)
	}
}
