package bootstrap

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"net/http"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// The audit trail names who revoked an agent. The store takes the actor from
// the request context, so only the wired server shows that it gets there.
func TestAgentRevocationNamesItsActorEndToEnd(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		cfg := testConfig("")
		cfg.Database = engineDatabase(t, engine)
		cfg.AgentGateway = bootconfig.AgentGatewayConfig{On: true, LeaseTTL: time.Minute, Heartbeat: 15 * time.Second}
		runtime, err := Open(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = runtime.Close() })
		server, err := runtime.NewAPIServer(ctx, cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
		c := apiClient{t: t, handler: server.Handler(), calls: new(int)}
		owner := login(c, "admin", "session-owner-secret-phrase")
		var me struct {
			ID int `json:"id"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/me", owner, nil, http.StatusOK, &me)

		now := time.Now().UTC()
		agent := resource.Agent{ID: "agent-1", Hostname: "web-01", AgentVersion: "1.0.0", OS: "linux", Architecture: "amd64",
			PublicKey: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32)).Public().(ed25519.PublicKey),
			LeaseID:   "lease-1", LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}
		if _, err := runtime.stores.Agents.RegisterAgent(ctx, agent, "req-1", resource.Enrollment{Shared: true}); err != nil {
			t.Fatal(err)
		}
		if status, body := c.call(http.MethodPost, "/api/v1/agents/agent-1/revoke", owner, nil); status != http.StatusNoContent {
			t.Fatalf("revoke = %d %s", status, body)
		}

		var events []domain.AuditEvent
		c.mustJSON(http.MethodGet, "/api/v1/audit/events?action="+domain.AuditAgentRevoked, owner, nil, http.StatusOK, &events)
		if len(events) != 1 {
			t.Fatalf("revocation events = %+v, want exactly 1", events)
		}
		if e := events[0]; me.ID == 0 || e.ActorUserID != me.ID || e.ActorUsername != "admin" || e.Source != "api" || e.RequestID == "" || e.TargetID != "agent-1" {
			t.Errorf("event = %+v, want it to name user %d (admin) and the request", e, me.ID)
		}
	})
}
