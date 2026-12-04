package nats_test

import (
	"context"
	"testing"
	"time"

	natsgo "github.com/nats-io/nats.go"

	natsbus "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/nats/natstest"
)

// The controller's own credential must be enough to acknowledge a command.
// NATS reports a denied acknowledgement only asynchronously, so the proof is
// that the next command arrives: one is in flight per agent at a time.
func TestControllerCredentialAcknowledgesCommands(t *testing.T) {
	server := natstest.Start(t)
	b, err := natsbus.New(natsbus.Config{URL: server.URL, Options: []natsgo.Option{
		natsgo.UserCredentials(server.ControllerCredentials(t, natsbus.ControllerPermissions()))}})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- b.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-served })
	for deadline := time.Now().Add(10 * time.Second); !b.Ready(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the broker did not become ready")
		}
	}

	const agent = "agent-a"
	if err := b.EnsureAgent(ctx, agent); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"first", "second"} {
		if err := b.Publish(ctx, agent, id, []byte(id)); err != nil {
			t.Fatal(err)
		}
	}
	for _, want := range []string{"first", "second"} {
		d, ok, err := b.Next(ctx, agent, 3*time.Second)
		if err != nil || !ok || string(d.Payload) != want {
			t.Fatalf("Next = %q, %v, %v; want %q", d.Payload, ok, err, want)
		}
		d.Ack()
	}
}
