package nats_test

import (
	"context"
	"testing"
	"time"

	natsserver "github.com/nats-io/nats-server/v2/server"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/broker/brokertest"
	natsbus "github.com/machinarchy/machinarchy/internal/broker/nats"
)

func TestContract(t *testing.T) { runContract(t, true) }

// TestContractViaBusNext consumes through Broker.Next, as the gateway does.
func TestContractViaBusNext(t *testing.T) { runContract(t, false) }

func runContract(t *testing.T, independentConsumer bool) {
	brokertest.Run(t, func(t *testing.T) *brokertest.Harness {
		server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
		if err != nil {
			t.Fatal(err)
		}
		go server.Start()
		if !server.ReadyForConnections(10 * time.Second) {
			t.Fatal("NATS did not start")
		}
		t.Cleanup(server.Shutdown)
		b, err := natsbus.New(natsbus.Config{URL: server.ClientURL()})
		if err != nil {
			t.Fatal(err)
		}
		nc, err := natsgo.Connect(server.ClientURL())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(nc.Close)
		js, err := jetstream.New(nc)
		if err != nil {
			t.Fatal(err)
		}
		h := &brokertest.Harness{
			Broker: b,
			Next: func(agentID string, wait time.Duration) (brokertest.Delivery, bool) {
				name, err := agentv1.CommandConsumer(agentID)
				if err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				consumer, err := js.Consumer(ctx, agentv1.CommandStream, name)
				if err != nil {
					t.Fatalf("consumer %s: %v", agentID, err)
				}
				batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(wait))
				if err != nil {
					t.Fatal(err)
				}
				for msg := range batch.Messages() {
					return brokertest.Delivery{Payload: msg.Data(), Ack: func() { _ = msg.Ack() }, Nack: func() { _ = msg.Nak() }}, true
				}
				return brokertest.Delivery{}, false
			},
		}
		if !independentConsumer {
			h.Next = nil
		}
		return h
	})
}

// After its last delivery NATS never offers a message again. That is counted,
// once, and the agent's next command follows.
func TestAMessageThatNATSGaveUpOnIsCounted(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(server.Shutdown)
	registry := prometheus.NewRegistry()
	b, err := natsbus.New(natsbus.Config{URL: server.ClientURL(), Registerer: registry})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-served; err != nil {
			t.Error(err)
		}
	})
	for deadline := time.Now().Add(10 * time.Second); !b.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the bus did not become ready")
		}
	}
	if err := b.EnsureAgent(ctx, "agent-a"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"bad", "good"} {
		if err := b.Publish(ctx, "agent-a", id, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	expectCount := func(want float64) {
		t.Helper()
		families, err := registry.Gather()
		if err != nil || len(families) != 1 || families[0].GetName() != "machinarchy_agent_delivery_broker_given_up_total" {
			t.Fatalf("metrics = %v, %v", families, err)
		}
		metric := families[0].GetMetric()[0]
		if got := metric.GetCounter().GetValue(); got != want {
			t.Fatalf("given up = %v, want %v", got, want)
		}
		if labels := metric.GetLabel(); len(labels) != 1 || labels[0].GetName() != "engine" {
			t.Fatalf("labels = %v, want the engine only", labels)
		}
	}
	deliveries := 0
	for {
		d, ok, err := b.Next(ctx, "agent-a", 5*time.Second)
		if err != nil || !ok {
			t.Fatalf("Next = %v, %v after %d deliveries", ok, err, deliveries)
		}
		if string(d.Payload) == "good" {
			d.Ack()
			break
		}
		if deliveries++; deliveries > 100 {
			t.Fatal("NATS never gave up")
		}
		expectCount(0)
		d.Nack()
	}
	expectCount(1)
}

// An agent that connects while the bus is still starting must be told it is
// unavailable, and must not read the connection the bus is still setting up:
// run with -race.
func TestEnsureAgentDuringStartIsUnavailableNotARace(t *testing.T) {
	server, err := natsserver.NewServer(&natsserver.Options{Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: t.TempDir(), NoLog: true, NoSigs: true})
	if err != nil {
		t.Fatal(err)
	}
	go server.Start()
	if !server.ReadyForConnections(10 * time.Second) {
		t.Fatal("NATS did not start")
	}
	t.Cleanup(server.Shutdown)
	b, err := natsbus.New(natsbus.Config{URL: server.ClientURL()})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx) }()
	deadline := time.Now().Add(10 * time.Second)
	for !b.Ready() {
		// Readiness only turns on while serving, so a success means it was on.
		if err := b.EnsureAgent(ctx, "agent-0123456789abcdef"); err == nil && !b.Ready() {
			t.Fatal("EnsureAgent succeeded before the bus was ready")
		}
		if time.Now().After(deadline) {
			t.Fatal("the bus did not become ready")
		}
	}
	cancel()
	if err := <-served; err != nil {
		t.Fatal(err)
	}
}
