package agentgateway_test

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/delivery"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// brokenSecrets cannot bind a command's secrets until it is repaired, as when
// the key that encrypted them is missing.
type brokenSecrets struct {
	repaired atomic.Bool
	tries    atomic.Int64
}

func (b *brokenSecrets) Input(context.Context, *resource.Operation, resource.ID) (json.RawMessage, bool, error) {
	b.tries.Add(1)
	if !b.repaired.Load() {
		return nil, false, errors.New("the secret cannot be read")
	}
	return json.RawMessage(`{"bound":true}`), true, nil
}

func (b *brokenSecrets) Values(context.Context, *resource.Operation, resource.ID) ([]byte, error) {
	return nil, agentgateway.ErrNotAuthorized
}

// brokenRequest queues a request whose secrets cannot be bound.
func brokenRequest(t *testing.T, i *installation) (r *replica, agentID, commandID string, secrets *brokenSecrets) {
	t.Helper()
	secrets = &brokenSecrets{}
	i.secrets = secrets
	r = i.start(options{})
	_, command := i.request(r, func(hostID string) string {
		agentID = i.register(r, i.hostToken(r, hostID))
		return agentID
	})
	return r, agentID, command.CommandID, secrets
}

// A command that cannot be prepared is tried again after a growing pause, and
// goes out before the ones behind it once it can be.
func TestACommandThatCannotBePreparedWaitsBeforeTheNextTry(t *testing.T) {
	for name, install := range engines {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, agentID, request, secrets := brokenRequest(t, install(t))
			behind := queueAck(t, r, agentID, "op-0000000002", time.Minute)
			// Tries at about 0 s, 1 s and 3 s; the next is at 7 s.
			if got, ok := next(t, r, agentID, 4*time.Second); ok {
				t.Fatalf("command %q was sent past one that cannot be prepared", got.command.CommandID)
			}
			if tries := secrets.tries.Load(); tries < 2 || tries > 3 {
				t.Fatalf("the command was tried %d times in 4 s, want 2 or 3", tries)
			}
			if got := sends(t, r, agentID, request); got != 0 {
				t.Fatalf("recorded %d sends of a command that was never sent", got)
			}
			secrets.repaired.Store(true)
			expect(t, r, agentID, request).delivery.Ack()
			expect(t, r, agentID, behind).delivery.Ack()
		})
	}
}

// A cancel queued while the head cannot be prepared goes out at the end of the
// pause, before that head, and does not make its next pause shorter.
func TestACancelGoesBeforeACommandThatCannotBePrepared(t *testing.T) {
	i := sqliteInstallation(t, delivery.Database)
	secrets := &brokenSecrets{}
	secrets.repaired.Store(true)
	i.secrets = secrets
	r := i.start(options{})
	var agentID string
	_, running := i.request(r, func(hostID string) string {
		agentID = i.register(r, i.hostToken(r, hostID))
		return agentID
	})
	expect(t, r, agentID, running.CommandID).delivery.Ack()
	secrets.repaired.Store(false)
	secrets.tries.Store(0)
	broken := i.requestAgain(r, running)
	// Tries at about 0 s and 1 s; the pause then lasts until 3 s.
	if got, ok := next(t, r, agentID, 1500*time.Millisecond); ok {
		t.Fatalf("command %q was sent", got.command.CommandID)
	}
	i.cancel(r, running)
	got, ok := next(t, r, agentID, 10*time.Second)
	if !ok || got.command.Type != agentv1.CommandOperationCancel || got.command.OperationID != running.AgentOperationID {
		t.Fatalf("next command = %+v (got one: %v), want the cancel", got.command, ok)
	}
	if tries := secrets.tries.Load(); tries != 2 {
		t.Fatalf("the broken command was tried %d times before the cancel, want 2", tries)
	}
	got.delivery.Ack()
	// Its next try is due now, and the one after that 4 s later.
	if got, ok := next(t, r, agentID, 2500*time.Millisecond); ok {
		t.Fatalf("command %q was sent", got.command.CommandID)
	}
	if tries := secrets.tries.Load(); tries != 3 {
		t.Fatalf("the broken command was tried %d times, want 3: the cancel reset its pause", tries)
	}
	secrets.repaired.Store(true)
	expect(t, r, agentID, broken.CommandID).delivery.Ack()
}

// The pause of one agent does not hold back another, and ends with the stream.
func TestThePauseIsPerAgentAndEndsWithTheStream(t *testing.T) {
	i := sqliteInstallation(t, delivery.Database)
	r, agentID, _, secrets := brokenRequest(t, i)
	other := i.register(r, contractToken)
	if _, ok, err := r.gateway.NextCommand(context.Background(), agentID, 5*time.Second); ok || err != nil {
		t.Fatalf("NextCommand = %v, %v", ok, err)
	}
	if secrets.tries.Load() != 1 {
		t.Fatalf("tries = %d, want 1", secrets.tries.Load())
	}
	id := queueAck(t, r, other, "op-0000000003", time.Minute)
	expect(t, r, other, id).delivery.Ack()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	if _, ok, err := r.gateway.NextCommand(ctx, agentID, time.Minute); ok || err != nil {
		t.Fatalf("NextCommand of an ended stream = %v, %v", ok, err)
	}
	if waited := time.Since(started); waited > 500*time.Millisecond {
		t.Fatalf("an ended stream waited %s", waited)
	}
}
