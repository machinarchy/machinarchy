package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testAgentIdentityEndsWithHost: removing a Host, or another machine taking its
// place, revokes the agent's identity and says so in the audit trail; the same
// machine joining again keeps it (ADR-134 §5).
func testAgentIdentityEndsWithHost(t *testing.T, f *fixture) {
	ctx, w := context.Background(), newHostWork(t, f)
	owner, now := f.member(t, "alice", domain.RoleOwner), time.Now().UTC().Truncate(time.Second)
	first, second := w.hosts[0], w.hosts[1]

	token := func(host *resource.Host) string {
		secret, record, err := resource.NewEnrollmentToken("", time.Hour, owner.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		record.HostID = string(host.Metadata.ID)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, record); err != nil {
			t.Fatal(err)
		}
		return secret
	}
	join := func(machine, request, secret string) (resource.Agent, error) {
		seed := sha256.Sum256([]byte(machine))
		return f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: "agent-" + machine, Hostname: machine, AgentVersion: "v0.13.5", OS: "linux",
			Architecture: "amd64", Capabilities: []string{}, PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "l",
			LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}, request, resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret)})
	}
	mustJoin := func(machine, request, secret string) {
		t.Helper()
		if _, err := join(machine, request, secret); err != nil {
			t.Fatalf("join %s: %v", machine, err)
		}
	}
	revoked := func(machine string) bool {
		t.Helper()
		agent, err := f.stores.Agents.GetAgent(ctx, "agent-"+machine)
		if err != nil {
			t.Fatal(err)
		}
		return agent.RevokedAt != nil
	}
	reasons := func() map[string]string {
		t.Helper()
		events, err := f.stores.Audit.ListAuditEvents(ctx, w.ws, domain.AuditFilter{Action: domain.AuditAgentRevoked})
		if err != nil {
			t.Fatal(err)
		}
		got := map[string]string{}
		for _, e := range events {
			got[e.TargetID] = e.Details["reason"] + " " + e.Details["host_id"]
		}
		return got
	}

	mustJoin("old", "r1", token(first))
	mustJoin("kept", "r2", token(second))

	// The same machine joining again with the same key does not revoke itself.
	mustJoin("old", "r3", token(first))
	if revoked("old") {
		t.Fatal("a machine that joined again lost its identity")
	}
	// A token that is refused changes nothing.
	used := token(second)
	mustJoin("kept", "r4", used)
	if _, err := join("intruder", "r5", used); !errors.Is(err, resource.ErrEnrollmentRejected) {
		t.Fatalf("a used token = %v", err)
	}
	if revoked("kept") || len(reasons()) != 0 {
		t.Fatalf("a refused join changed something: %v", reasons())
	}
	// Another machine takes the place of the Host.
	mustJoin("new", "r6", token(first))
	if !revoked("old") || revoked("new") || revoked("kept") {
		t.Fatalf("replaced: old %v new %v kept %v", revoked("old"), revoked("new"), revoked("kept"))
	}
	if got := reasons()["agent-old"]; got != "replaced "+string(first.Metadata.ID) {
		t.Fatalf("audit of the replaced agent = %q", got)
	}
	// The Host is removed.
	stored, err := f.stores.ResourceHosts.GetHost(ctx, w.ws, second.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.DeleteHost(ctx, w.ws, second.Metadata.ID, stored.Metadata.Revision); err != nil {
		t.Fatal(err)
	}
	if !revoked("kept") || revoked("new") {
		t.Fatalf("removed: kept %v new %v", revoked("kept"), revoked("new"))
	}
	if got := reasons()["agent-kept"]; got != "host removed "+string(second.Metadata.ID) {
		t.Fatalf("audit of the removed Host's agent = %q", got)
	}
	// Nothing lets a revoked key back in.
	if _, err := join("old", "r7", token(first)); !errors.Is(err, resource.ErrAgentRevoked) {
		t.Fatalf("a revoked key = %v", err)
	}
}
