package agentgateway

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

// A renewal from a wrong clock is refused as before, and only an agent that
// is known and not revoked is told the time and remembered (roadmap 161.7).
func TestAWrongClockIsNamed(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	id := f.register(agent, enrollmentToken, "req-1").AgentID
	renew := func(signer byte, agentID string, sentAt time.Time) error {
		t.Helper()
		raw, err := agentv1.Seal(key(signer), agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
			RequestID: "clock-1", AgentVersion: "v0.13.5", AgentID: agentID, LeaseID: "lease-x", SentAt: sentAt})
		if err != nil {
			t.Fatal(err)
		}
		answer, err := f.gateway.Renew(context.Background(), raw, ClientCert{}, nil)
		if answer != nil && err != nil {
			t.Fatal("an answer with an error")
		}
		return err
	}
	recorded := func() time.Duration {
		f.store.mu.Lock()
		defer f.store.mu.Unlock()
		return f.store.agents[id].ClockOff
	}
	slow := time.Now().Add(-5 * time.Minute)
	f.gateway.now = func() time.Time { return time.Now().Add(time.Minute) } // the lease ran out

	// Another key, or an agent nobody knows: nothing is said or kept.
	for name, err := range map[string]error{"wrong signature": renew(3, id, slow), "unknown agent": renew(2, "agent-nobody", slow)} {
		var clock *ClockError
		if errors.As(err, &clock) || recorded() != 0 {
			t.Fatalf("%s = %v, recorded %s", name, err, recorded())
		}
	}
	err := renew(2, id, slow)
	var clock *ClockError
	if !errors.As(err, &clock) || !errors.Is(err, ErrNotAuthorized) || time.Since(clock.ServerTime).Abs() > 2*time.Minute {
		t.Fatalf("a slow clock = %v", err)
	}
	if off := recorded(); off.Round(time.Minute) != -6*time.Minute {
		t.Fatalf("recorded %s", off)
	}

	if err := f.store.RevokeAgent(context.Background(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
	err = renew(2, id, time.Now().Add(9*time.Minute))
	clock = nil
	if errors.As(err, &clock) || !errors.Is(err, ErrNotAuthorized) || recorded().Round(time.Minute) != -6*time.Minute {
		t.Fatalf("a revoked agent = %v, recorded %s", err, recorded())
	}
}

// One old message sent again and again costs a read each time: it writes at
// most once a minute, nothing while the agent renews, also when many arrive at
// once. It asks no rate limit: the agent's is left alone, and the call counts
// against its connection and address like any that proves nothing (161.11).
func TestAWrongClockPathIsLimited(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	id := f.register(agent, enrollmentToken, "req-1").AgentID
	old, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "old-1", AgentVersion: "v0.14.0", AgentID: id, LeaseID: "lease-x", SentAt: time.Now().Add(-24 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	send := func() {
		var clock *ClockError
		if _, err := f.gateway.Renew(context.Background(), old, ClientCert{}, func(key string) bool {
			t.Errorf("asked the rate limit %q", key)
			return true
		}); !errors.As(err, &clock) {
			t.Errorf("refusal = %v", err)
		}
	}
	writes := func() int {
		f.store.mu.Lock()
		defer f.store.mu.Unlock()
		return f.store.clockWrites
	}
	// The lease is live: the refusal says the time, and nothing is written.
	send()
	if writes() != 0 {
		t.Fatalf("%d writes while the agent renews", writes())
	}
	// The lease ran out. The row the gateway read cannot hold them back: all of
	// these read it before the first write.
	f.store.forgetClockNotes = true
	f.gateway.now = func() time.Time { return time.Now().Add(time.Hour) }
	var wait sync.WaitGroup
	for range 20 {
		wait.Add(1)
		go func() { defer wait.Done(); send() }()
	}
	wait.Wait()
	if writes() != 1 {
		t.Fatalf("%d writes for one message 20 times at once, want 1", writes())
	}
	f.gateway.now = func() time.Time { return time.Now().Add(time.Hour + 2*time.Minute) }
	send()
	if writes() != 2 {
		t.Fatalf("%d writes after a minute, want 2", writes())
	}
}
