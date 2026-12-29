package agentgateway

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

// While two machines use an identity, neither gets work: no command stream,
// none that is open goes on, and no secret. They go on renewing, so that it
// stays visible whether both are there (ADR-134 §2).
func TestAnIdentityOnTwoMachinesGetsNoWork(t *testing.T) {
	f := newFixture(t)
	agent := key(2)
	first := f.register(agent, enrollmentToken, "req-1")
	if first.Error != nil {
		t.Fatalf("registration = %+v", first)
	}
	ctx := context.Background()
	if err := f.gateway.CheckStream(ctx, first.AgentID); err != nil {
		t.Fatalf("stream before = %v", err)
	}
	now := time.Now().UTC()
	f.store.mu.Lock()
	f.store.agents[first.AgentID].SharedSince = &now
	f.store.mu.Unlock()

	renewed := f.renew(agent, first.AgentID)
	if renewed == nil || renewed.Error != nil || renewed.Lease == nil {
		t.Fatalf("renewal = %+v", renewed)
	}
	if err := f.gateway.CheckStream(ctx, first.AgentID); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("open stream = %v", err)
	}
	stream, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: "stream-1", AgentVersion: "v0.13.5", AgentID: first.AgentID, LeaseID: renewed.Lease.LeaseID, SentAt: time.Now().UTC()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.gateway.AuthenticateStream(ctx, stream, ClientCert{}); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("new stream = %v", err)
	}
	if _, err := f.gateway.workingAgent(ctx, first.AgentID); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("delivery and secrets = %v", err)
	}
	if _, err := f.gateway.liveAgent(ctx, first.AgentID); err != nil {
		t.Fatalf("results are still taken: %v", err)
	}
}
