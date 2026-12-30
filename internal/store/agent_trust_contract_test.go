package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testAgentIdentityTrust: an owner lets a Host go on once one machine alone
// has renewed for ten minutes, and a copy that comes back is found again
// (ADR-134 §3).
func testAgentIdentityTrust(t *testing.T, f *fixture) {
	ctx, w := context.Background(), newHostWork(t, f)
	owner, start := f.member(t, "alice", domain.RoleOwner), time.Now().UTC().Truncate(time.Second)
	host, other := w.hosts[0].Metadata.ID, w.hosts[1].Metadata.ID
	secret, token, err := resource.NewEnrollmentToken("", time.Hour, owner.ID, start)
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = string(host)
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("trust"))
	const id = "agent-trust"
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", AgentVersion: "v0.13.5", OS: "linux", Architecture: "amd64",
		Capabilities: []string{}, PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0",
		LeaseExpiresAt: start.Add(time.Minute), RegisteredAt: start, LastSeenAt: start}, "r1", resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret)}); err != nil {
		t.Fatal(err)
	}
	// Each machine names the lease it got last.
	held := map[string]string{"a": "L0", "b": "L0"}
	lease, address := 0, map[string]string{"a": "198.51.100.1", "b": "203.0.113.9"}
	renew := func(machine string, at time.Time) {
		t.Helper()
		lease++
		next := fmt.Sprintf("L%d", lease)
		if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, NamedLeaseID: held[machine], SharedWindow: 2 * time.Minute,
			Address: address[machine], LeaseID: next, ExpiresAt: at.Add(time.Minute), Now: at}); err != nil {
			t.Fatal(err)
		}
		held[machine] = next
	}
	command := func(hostID resource.ID, at time.Time) resource.TrustAgentCommand {
		return resource.TrustAgentCommand{WorkspaceID: w.ws, HostID: hostID, AgentID: id, ExpectedAddress: address["a"], AloneFor: 10 * time.Minute, Now: at}
	}
	trust := func(hostID resource.ID, at time.Time) error {
		_, err := f.stores.Agents.TrustAgentIdentity(ctx, command(hostID, at))
		return err
	}
	shared := func() bool {
		t.Helper()
		agent, err := f.stores.Agents.GetAgent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return agent.SharedSince != nil
	}

	at := start
	if err := trust(host, at); !errors.Is(err, resource.ErrAgentNotShared) {
		t.Fatalf("trust with nothing to settle = %v", err)
	}
	if err := trust(other, at); !errors.Is(err, resource.ErrHostNotBound) {
		t.Fatalf("trust of a host without an agent = %v", err)
	}
	for _, machine := range []string{"a", "b", "a", "b", "a"} {
		at = at.Add(7 * time.Second)
		renew(machine, at)
	}
	if !shared() {
		t.Fatal("two machines were not noticed")
	}
	last := at
	// The other machine was there a moment ago: both addresses are named.
	err = trust(host, last.Add(time.Second))
	if !errors.Is(err, resource.ErrAgentOnTwoMachines) || !strings.Contains(err.Error(), address["a"]) || !strings.Contains(err.Error(), address["b"]) {
		t.Fatalf("trust while both are there = %v", err)
	}
	// Only "a" goes on, not yet long enough.
	for range 9 {
		at = at.Add(time.Minute)
		renew("a", at)
	}
	if err := trust(host, last.Add(9*time.Minute+30*time.Second)); !errors.Is(err, resource.ErrAgentOnTwoMachines) {
		t.Fatalf("trust after nine minutes = %v", err)
	}
	// A machine that does not renew cannot be let go on.
	if err := trust(host, last.Add(time.Hour)); !errors.Is(err, resource.ErrAgentNotConnected) {
		t.Fatalf("trust with nobody there = %v", err)
	}
	// A machine that was silent longer than its lease starts the ten minutes
	// again: the other one may have been quiet with it.
	at = last.Add(20 * time.Minute)
	renew("a", at)
	if err := trust(host, at); !errors.Is(err, resource.ErrAgentOnTwoMachines) {
		t.Fatalf("trust right after a break = %v", err)
	}
	for range 12 {
		at = at.Add(50 * time.Second)
		renew("a", at)
	}
	// The owner lets go on what they were shown: another machine, or another
	// agent, is refused and named.
	for name, change := range map[string]func(*resource.TrustAgentCommand){
		"another address": func(c *resource.TrustAgentCommand) { c.ExpectedAddress = address["b"] },
		"another agent":   func(c *resource.TrustAgentCommand) { c.AgentID = "agent-before" },
	} {
		cmd := command(host, at)
		change(&cmd)
		if _, err := f.stores.Agents.TrustAgentIdentity(ctx, cmd); !errors.Is(err, resource.ErrAgentMoved) || !strings.Contains(err.Error(), address["a"]) {
			t.Fatalf("trust of %s = %v", name, err)
		}
		if !shared() {
			t.Fatalf("a refused trust (%s) ended the shared state", name)
		}
	}
	agent, err := f.stores.Agents.TrustAgentIdentity(ctx, command(host, at))
	if err != nil || agent.ID != id || shared() {
		t.Fatalf("trust after ten minutes alone = %+v, %v", agent, err)
	}
	events, err := f.stores.Audit.ListAuditEvents(ctx, w.ws, domain.AuditFilter{Action: domain.AuditAgentTrusted})
	if err != nil || len(events) != 1 || events[0].TargetID != id || events[0].Details["host_id"] != string(host) || events[0].Details["address"] != address["a"] {
		t.Fatalf("audit = %+v, %v", events, err)
	}
	// The one that was let go on stays so; a copy that comes back is found again.
	for range 3 {
		at = at.Add(7 * time.Second)
		renew("a", at)
	}
	if shared() {
		t.Fatal("one machine was found to be two")
	}
	for _, machine := range []string{"b", "a", "b", "a"} {
		at = at.Add(7 * time.Second)
		renew(machine, at)
	}
	if !shared() {
		t.Fatal("the copy that came back was not noticed")
	}
	// Three machines in a ring keep passing over each other, so none of them is
	// ever alone long enough to be let go on.
	held["c"], address["c"] = held["a"], "192.0.2.44"
	for range 60 {
		for _, machine := range []string{"a", "b", "c"} {
			at = at.Add(5 * time.Second)
			renew(machine, at)
		}
	}
	if err := trust(host, at); !errors.Is(err, resource.ErrAgentOnTwoMachines) {
		t.Fatalf("trust while three renew = %v", err)
	}
}
