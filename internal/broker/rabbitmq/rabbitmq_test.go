package rabbitmq_test

import (
	"context"
	"errors"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"github.com/machinarchy/machinarchy/internal/broker"
	"github.com/machinarchy/machinarchy/internal/broker/brokertest"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq"
	"github.com/machinarchy/machinarchy/internal/broker/rabbitmq/rabbitmqtest"
)

// The contract needs a broker (see CONTRIBUTING.md). Start one and point the
// test at it; the management URL gives each subtest its own virtual host:
//
//	docker run --rm -p 5672:5672 -p 15672:15672 -e RABBITMQ_SERVER_ADDITIONAL_ERL_ARGS="-rabbit loopback_users []" rabbitmq:4-management
//	MACHINARCHY_TEST_AMQP_URL=amqp://guest:guest@127.0.0.1:5672/ MACHINARCHY_TEST_AMQP_MANAGEMENT_URL=http://127.0.0.1:15672 go test ./internal/broker/rabbitmq/

func TestContract(t *testing.T)           { runContract(t, true) }
func TestContractViaBusNext(t *testing.T) { runContract(t, false) }

func runContract(t *testing.T, independentConsumer bool) {
	brokertest.Run(t, func(t *testing.T) *brokertest.Harness {
		url := rabbitmqtest.URL(t)
		conn, err := amqp.Dial(url)
		if err != nil {
			t.Fatalf("connect to RabbitMQ: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		ch, err := conn.Channel()
		if err != nil {
			t.Fatal(err)
		}
		reset := func() {
			for _, id := range []string{"agent-a", "agent-b"} {
				name, _ := rabbitmq.CommandQueue(id)
				_, _ = ch.QueueDelete(name, false, false, false)
			}
		}
		reset()
		t.Cleanup(reset)

		b, err := rabbitmq.New(rabbitmq.Config{URL: url, AckWait: 500 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		h := &brokertest.Harness{
			Broker: b,
		}
		if independentConsumer {
			h.Next = func(agentID string, wait time.Duration) (brokertest.Delivery, bool) {
				name, err := rabbitmq.CommandQueue(agentID)
				if err != nil {
					t.Fatal(err)
				}
				c, err := conn.Channel()
				if err != nil {
					t.Fatal(err)
				}
				// A consumer of its own, as another controller would be.
				if err := c.Qos(1, 0, false); err != nil {
					t.Fatal(err)
				}
				messages, err := c.Consume(name, "", false, false, false, false, nil)
				if err != nil {
					t.Fatal(err)
				}
				select {
				case msg := <-messages:
					settle := func(f func() error) func() { return func() { _ = f(); _ = c.Close() } }
					return brokertest.Delivery{Payload: msg.Body, Ack: settle(func() error { return msg.Ack(false) }), Nack: settle(func() error { return msg.Nack(false, true) })}, true
				case <-time.After(wait):
					_ = c.Close()
					return brokertest.Delivery{}, false
				}
			}
		} else {
			h.RedeliversOnTimeout = true
		}
		return h
	})
}

// TestErrors covers behaviour outside the shared contract.
func TestErrors(t *testing.T) {
	if _, err := rabbitmq.New(rabbitmq.Config{}); err == nil {
		t.Fatal("New without URL must fail")
	}
	b, err := rabbitmq.New(rabbitmq.Config{URL: "amqp://127.0.0.1:1/"})
	if err != nil {
		t.Fatal(err)
	}
	if b.Ready() {
		t.Fatal("ready before Serve")
	}
	if err := b.Publish(context.Background(), "agent-a", "m", []byte("x")); !errors.Is(err, broker.ErrUnavailable) {
		t.Fatalf("Publish before Serve = %v, want ErrUnavailable", err)
	}
	if _, _, err := b.Next(context.Background(), "agent-a", time.Millisecond); !errors.Is(err, broker.ErrUnavailable) {
		t.Fatalf("Next before Serve = %v, want ErrUnavailable", err)
	}
	if err := b.Publish(context.Background(), "../bad", "m", nil); err == nil {
		t.Fatal("an invalid agent ID must be refused")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := b.Serve(ctx); err == nil {
		t.Fatal("Serve with an unreachable broker must fail")
	}
}

// gate is a TCP proxy to the broker that can hold back either direction, as a
// broker that does not read, or whose answers do not arrive.
type gate struct {
	mu               sync.Mutex
	changed          *sync.Cond
	toHeld, fromHeld bool
	closed           bool
}

func newGate(t *testing.T, target string) (*gate, string) {
	t.Helper()
	parsed, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := &gate{}
	g.changed = sync.NewCond(&g.mu)
	server := parsed.Host
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			client, err := listener.Accept()
			if err != nil {
				return
			}
			broker, err := net.Dial("tcp", server)
			if err != nil {
				_ = client.Close()
				continue
			}
			wg.Go(func() { g.copy(broker, client, &g.toHeld) })
			wg.Go(func() { g.copy(client, broker, &g.fromHeld) })
		}
	})
	t.Cleanup(func() {
		_ = listener.Close()
		g.mu.Lock()
		g.closed = true
		g.mu.Unlock()
		g.changed.Broadcast()
		wg.Wait()
	})
	parsed.Host = listener.Addr().String()
	return g, parsed.String()
}

func (g *gate) copy(dst, src net.Conn, held *bool) {
	defer func() { _ = dst.Close(); _ = src.Close() }()
	buffer := make([]byte, 4096)
	for {
		n, err := src.Read(buffer)
		g.mu.Lock()
		for *held && !g.closed {
			g.changed.Wait()
		}
		g.mu.Unlock()
		if _, writeErr := dst.Write(buffer[:n]); err != nil || writeErr != nil {
			return
		}
	}
}

// hold sets which directions are held back.
func (g *gate) hold(to, from bool) {
	g.mu.Lock()
	g.toHeld, g.fromHeld = to, from
	g.mu.Unlock()
	g.changed.Broadcast()
}

// serving returns a broker on url that serves until the test ends.
func serving(t *testing.T, url string) *rabbitmq.Broker {
	t.Helper()
	b, err := rabbitmq.New(rabbitmq.Config{URL: url})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("Serve returned %v", err)
		}
	})
	for deadline := time.Now().Add(10 * time.Second); !b.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("bus not ready")
		}
	}
	return b
}

func publishFor(t *testing.T, b *rabbitmq.Broker, limit time.Duration, agent, id string) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	return b.Publish(ctx, agent, id, []byte(id))
}

func expectInOrder(t *testing.T, b *rabbitmq.Broker, agent string, want ...string) {
	t.Helper()
	for _, id := range want {
		d, ok, err := b.Next(context.Background(), agent, 5*time.Second)
		if err != nil || !ok || string(d.Payload) != id {
			t.Fatalf("Next = %q, %v, %v; want %q", d.Payload, ok, err, id)
		}
		d.Ack()
	}
	if d, ok, err := b.Next(context.Background(), agent, 300*time.Millisecond); ok || err != nil {
		t.Fatalf("Next = %q, %v, %v; want nothing more", d.Payload, ok, err)
	}
}

// A message that got no answer in time must not lend its late confirmation to
// the next one, and trying it again stores no copy.
func TestEachMessageHasItsOwnConfirmation(t *testing.T) {
	g, url := newGate(t, rabbitmqtest.URL(t))
	b := serving(t, url)
	if err := b.EnsureAgent(context.Background(), "agent-a"); err != nil {
		t.Fatal(err)
	}
	g.hold(false, true) // the broker stores "one", its answer is held back
	if err := publishFor(t, b, 500*time.Millisecond, "agent-a", "one"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("publish without an answer = %v, want a deadline error", err)
	}
	g.hold(true, false) // now the answer to "one" arrives, and "two" is not sent
	if err := publishFor(t, b, 500*time.Millisecond, "agent-a", "two"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("publish of a message the broker never got = %v, want a deadline error", err)
	}
	g.hold(false, false)
	for _, id := range []string{"one", "two", "three"} {
		if err := publishFor(t, b, 5*time.Second, "agent-a", id); err != nil {
			t.Fatalf("publish %s: %v", id, err)
		}
	}
	expectInOrder(t, b, "agent-a", "one", "two", "three")
}

// A new agent's queue cannot be made while the broker does not answer; that
// must end with the caller too.
func TestPublishToANewAgentEndsWithItsContext(t *testing.T) {
	g, url := newGate(t, rabbitmqtest.URL(t))
	b := serving(t, url)
	g.hold(true, false)
	done := make(chan error, 1)
	go func() { done <- publishFor(t, b, 300*time.Millisecond, "agent-a", "one") }()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("publish = %v, want a deadline error", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("publish outlived its context")
	}
	g.hold(false, false)
	if err := publishFor(t, b, 5*time.Second, "agent-a", "one"); err != nil {
		t.Fatal(err)
	}
	expectInOrder(t, b, "agent-a", "one")
}

func TestPublishNoticesAQueueThatIsGone(t *testing.T) {
	url := rabbitmqtest.URL(t)
	b := serving(t, url)
	if err := publishFor(t, b, 5*time.Second, "agent-a", "one"); err != nil {
		t.Fatal(err)
	}
	expectInOrder(t, b, "agent-a", "one")
	conn, err := amqp.Dial(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	ch, err := conn.Channel()
	if err != nil {
		t.Fatal(err)
	}
	name, _ := rabbitmq.CommandQueue("agent-a")
	if _, err := ch.QueueDelete(name, false, false, false); err != nil {
		t.Fatal(err)
	}
	if err := publishFor(t, b, 5*time.Second, "agent-a", "two"); err == nil {
		t.Fatal("a message without a queue was reported as stored")
	}
	if err := publishFor(t, b, 5*time.Second, "agent-a", "two"); err != nil {
		t.Fatalf("the queue was not made again: %v", err)
	}
	expectInOrder(t, b, "agent-a", "two")
}
