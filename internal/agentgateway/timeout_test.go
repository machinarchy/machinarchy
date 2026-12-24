package agentgateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// hungStore answers a call only when its context ends, like a database that
// stopped responding.
type hungStore struct {
	*memStore
	register, lookup, renew bool
}

func hang(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("the store call had no deadline")
	}
}

func (s *hungStore) RegisterAgent(ctx context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (resource.Agent, error) {
	if s.register {
		return resource.Agent{}, hang(ctx)
	}
	return s.memStore.RegisterAgent(ctx, agent, requestID, enrollment)
}

func (s *hungStore) GetAgent(ctx context.Context, id string) (*resource.Agent, error) {
	if s.lookup {
		return nil, hang(ctx)
	}
	return s.memStore.GetAgent(ctx, id)
}

func (s *hungStore) RenewAgentLease(ctx context.Context, cmd resource.RenewAgentLeaseCommand) error {
	if s.renew {
		return hang(ctx)
	}
	return s.memStore.RenewAgentLease(ctx, cmd)
}

func TestAHungStoreFailsWithinTheConnectTimeout(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	registered := f.register(agent, enrollmentToken, "req-1")
	if registered.Error != nil {
		t.Fatalf("registration = %+v", registered)
	}
	store := &hungStore{memStore: f.store}
	f.gateway.store = store
	f.gateway.cfg.ConnectTimeout = 50 * time.Millisecond
	within := func(name string, call func()) {
		t.Helper()
		start := time.Now()
		call()
		if elapsed := time.Since(start); elapsed > 5*time.Second {
			t.Fatalf("%s took %v", name, elapsed)
		}
	}
	unavailable := func(e *agentv1.Error) bool { return e != nil && e.Code == agentv1.ErrorUnavailable && e.Retryable }

	store.register = true
	within("register", func() {
		if got := f.register(key(3), enrollmentToken, "req-2"); !unavailable(got.Error) || got.AgentID != "" {
			t.Fatalf("register = %+v, want retryable unavailable", got)
		}
	})
	store.register, store.renew = false, true
	// A known key re-enrolling records its new lease.
	within("re-register", func() {
		if got := f.register(agent, enrollmentToken, "req-3"); !unavailable(got.Error) {
			t.Fatalf("re-register = %+v, want retryable unavailable", got)
		}
	})
	within("renew", func() {
		if got := f.renew(agent, registered.AgentID); got == nil || !unavailable(got.Error) {
			t.Fatalf("renew = %+v, want retryable unavailable", got)
		}
	})
	store.renew, store.lookup = false, true
	renewal, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "renew-1", AgentID: registered.AgentID, LeaseID: "lease-x", AgentVersion: "1.0.0", SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	// Without the key the signature cannot be checked, so there is no signed answer.
	within("renew key lookup", func() {
		if out, err := f.gateway.Renew(context.Background(), renewal, ClientCert{}, nil); out != nil || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("renew = %d bytes, %v; want ErrUnavailable", len(out), err)
		}
	})
	within("open stream", func() {
		if err := f.gateway.CheckStream(context.Background(), registered.AgentID); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("CheckStream = %v, want ErrUnavailable", err)
		}
	})
}
