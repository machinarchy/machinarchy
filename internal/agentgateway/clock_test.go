package agentgateway

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAgentLeaseExpiryFollowsTheClock(t *testing.T) {
	f := newFixture(t)
	now := time.Date(2030, 5, 1, 12, 0, 0, 0, time.UTC)
	f.gateway.now = func() time.Time { return now }
	// The request is dated by the wall clock, which the gateway compares with
	// the message, not with its lease clock.
	registered := f.register(key(2), enrollmentToken, "req-1")
	if registered.Error != nil || registered.Lease == nil {
		t.Fatalf("registration = %+v", registered)
	}

	if _, err := f.gateway.liveAgent(context.Background(), registered.AgentID); err != nil {
		t.Fatalf("agent within its lease: %v", err)
	}
	now = registered.Lease.ExpiresAt
	if _, err := f.gateway.liveAgent(context.Background(), registered.AgentID); !errors.Is(err, ErrNotAuthorized) {
		t.Fatalf("agent at the end of its lease = %v, want ErrNotAuthorized", err)
	}
}
