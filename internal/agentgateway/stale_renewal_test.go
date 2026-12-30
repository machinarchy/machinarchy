package agentgateway

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"testing"
	"time"

	dto "github.com/prometheus/client_model/go"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// renewalSentAt returns a signed renewal dated sentAt.
func renewalSentAt(t *testing.T, agent ed25519.PrivateKey, agentID string, sentAt time.Time) []byte {
	t.Helper()
	raw, err := agentv1.Seal(agent, agentv1.KindRenewRequest, &agentv1.RenewRequest{ProtocolVersion: agentv1.ProtocolVersion,
		RequestID: fmt.Sprintf("renew-%d", renewals.Add(1)), AgentID: agentID, LeaseID: "lease-x", AgentVersion: "0.1.0", SentAt: sentAt.UTC()})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (f *fixture) agent(agentID string) resource.Agent {
	f.t.Helper()
	agent, err := f.store.GetAgent(context.Background(), agentID)
	if err != nil {
		f.t.Fatal(err)
	}
	return *agent
}

func (f *fixture) clockRefusals() float64 {
	f.t.Helper()
	var metric dto.Metric
	if err := f.gateway.metrics.renewals.WithLabelValues("clock").Write(&metric); err != nil {
		f.t.Fatal(err)
	}
	return metric.GetCounter().GetValue()
}

// A captured renewal that is sent again later must not keep the lease of an
// agent alive that is gone, nor bring back the version it had.
func TestRenewalOutsideTheClockSkewIsRefused(t *testing.T) {
	for name, offset := range map[string]time.Duration{
		"an old renewal":           -agentv1.MaxClockSkew - time.Second,
		"a very old renewal":       -30 * 24 * time.Hour,
		"a renewal in the future":  agentv1.MaxClockSkew + 10*time.Second,
		"one from a distant clock": 10 * 365 * 24 * time.Hour,
	} {
		for _, revoked := range []bool{false, true} {
			if revoked {
				name += ", revoked agent"
			}
			t.Run(name, func(t *testing.T) {
				f := newFixture(t)
				registered := f.register(key(2), enrollmentToken, "req-1")
				if registered.Error != nil {
					t.Fatalf("registration = %+v", registered)
				}
				if revoked {
					if err := f.gateway.Revoke(context.Background(), registered.AgentID); err != nil {
						t.Fatal(err)
					}
				}
				before := f.agent(registered.AgentID)
				asked := false
				allow := func(string) bool { asked = true; return true }
				reply, err := f.gateway.Renew(context.Background(), renewalSentAt(t, key(2), registered.AgentID, time.Now().Add(offset)), ClientCert{}, allow)
				if !errors.Is(err, ErrNotAuthorized) || reply != nil {
					t.Fatalf("answer = %d bytes, %v; want none and ErrNotAuthorized", len(reply), err)
				}
				if asked {
					t.Error("a replayed renewal used up the agent's own rate limit")
				}
				after := f.agent(registered.AgentID)
				if after.LeaseID != before.LeaseID || !after.LeaseExpiresAt.Equal(before.LeaseExpiresAt) ||
					!after.LastSeenAt.Equal(before.LastSeenAt) || after.AgentVersion != before.AgentVersion {
					t.Errorf("agent changed from %+v to %+v", before, after)
				}
				if got := f.clockRefusals(); got != 1 {
					t.Errorf(`lease_renewals_total{outcome="clock"} = %v, want 1`, got)
				}
			})
		}
	}
}

func TestRenewalWithinTheClockSkewIsAccepted(t *testing.T) {
	f := newFixture(t)
	registered := f.register(key(2), enrollmentToken, "req-1")
	for name, offset := range map[string]time.Duration{
		"clock behind": -agentv1.MaxClockSkew + 10*time.Second,
		"clock ahead":  agentv1.MaxClockSkew - time.Second,
	} {
		// The second one is the retry of an agent that did not get the answer:
		// a new request, as the agent makes one for every attempt.
		for _, attempt := range []string{"first", "retry"} {
			raw := renewalSentAt(t, key(2), registered.AgentID, time.Now().Add(offset))
			reply, err := f.gateway.Renew(context.Background(), raw, ClientCert{}, nil)
			if err != nil {
				t.Fatalf("%s, %s: %v", name, attempt, err)
			}
			var response agentv1.RenewResponse
			if err := agentv1.Open(key(1).Public().(ed25519.PublicKey), agentv1.KindRenewResponse, reply, agentv1.MaxControlMessageBytes, &response); err != nil {
				t.Fatal(err)
			}
			if response.Error != nil || response.Lease == nil || response.Lease.LeaseID != f.agent(registered.AgentID).LeaseID {
				t.Fatalf("%s, %s: response = %+v", name, attempt, response)
			}
		}
	}
}

// Only the agent's own signature makes a date worth judging: a forged message
// is counted as invalid, not as a wrong clock.
func TestForgedOldRenewalIsNotCountedAsAWrongClock(t *testing.T) {
	f := newFixture(t)
	registered := f.register(key(2), enrollmentToken, "req-1")
	reply, err := f.gateway.Renew(context.Background(), renewalSentAt(t, key(9), registered.AgentID, time.Now().Add(-time.Hour)), ClientCert{}, nil)
	if reply != nil || err != nil {
		t.Fatalf("answer = %d bytes, %v; want none", len(reply), err)
	}
	if got := f.clockRefusals(); got != 0 {
		t.Errorf(`lease_renewals_total{outcome="clock"} = %v, want 0`, got)
	}
}
