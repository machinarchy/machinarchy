package agentgateway

import (
	"context"
	"errors"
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

	// Another key, or an agent nobody knows: nothing is said or kept.
	for name, err := range map[string]error{"wrong signature": renew(3, id, slow), "unknown agent": renew(2, "agent-nobody", slow)} {
		var clock *ClockError
		if errors.As(err, &clock) || recorded() != 0 {
			t.Fatalf("%s = %v, recorded %s", name, err, recorded())
		}
	}
	err := renew(2, id, slow)
	var clock *ClockError
	if !errors.As(err, &clock) || !errors.Is(err, ErrNotAuthorized) || time.Since(clock.ServerTime).Abs() > time.Minute {
		t.Fatalf("a slow clock = %v", err)
	}
	if off := recorded(); off.Round(time.Minute) != -5*time.Minute {
		t.Fatalf("recorded %s", off)
	}

	if err := f.store.RevokeAgent(context.Background(), id, time.Now()); err != nil {
		t.Fatal(err)
	}
	err = renew(2, id, time.Now().Add(9*time.Minute))
	clock = nil
	if errors.As(err, &clock) || !errors.Is(err, ErrNotAuthorized) || recorded().Round(time.Minute) != -5*time.Minute {
		t.Fatalf("a revoked agent = %v, recorded %s", err, recorded())
	}
}
