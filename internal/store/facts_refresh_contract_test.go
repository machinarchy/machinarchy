package store_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/agentgateway"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testHostsDueForFacts(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID // agents live in the default workspace
	owner := f.member(t, "facts-refresh-owner", domain.RoleOwner)
	now := time.Now().UTC()
	due := f.stores.Operations.(resource.FactsRefreshRepository)
	facts := f.stores.Operations.(resource.HostFactsRepository)

	profile, revision, err := resource.NewAccessProfile(ws, "agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}, owner.ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	offered := func(name string) []string {
		if name == "stale" { // an agent without the capability
			return []string{"system.facts"}
		}
		return []string{"system.facts", "system.packages"}
	}
	names := map[resource.ID]string{}
	hosts := map[string]*resource.Host{}
	agents := map[string]string{}
	add := func(name string, bind bool) {
		t.Helper()
		host, err := resource.NewHost(ws, 0, name, nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
			t.Fatal(err)
		}
		names[host.Metadata.ID], hosts[name] = name, host
		if !bind {
			return
		}
		secret, token, err := agentgateway.NewEnrollmentToken("", 0, owner.ID, now)
		if err != nil {
			t.Fatal(err)
		}
		token.HostID = string(host.Metadata.ID)
		if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
			t.Fatal(err)
		}
		seed := append(make([]byte, ed25519.SeedSize-1), byte(len(hosts)))
		agent, err := f.stores.Agents.RegisterAgent(ctx, agentgateway.Agent{ID: "agent-" + name, Hostname: "h",
			PublicKey: ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey), LeaseID: "lease", Capabilities: offered(name),
			LeaseExpiresAt: now.Add(time.Minute), RegisteredAt: now, LastSeenAt: now}, "req-"+name,
			agentgateway.Enrollment{TokenHash: agentgateway.HashEnrollmentToken(secret), Hostname: "h"})
		if err != nil {
			t.Fatal(err)
		}
		agents[name] = agent.ID
	}
	for _, name := range []string{"missing", "fresh", "stale", "waiting", "recent", "old", "manual", "revoked"} {
		add(name, true)
	}
	add("unbound", false)

	cutoff := now.Add(-time.Hour)
	for name, at := range map[string]time.Time{"fresh": now, "stale": now.Add(-2 * time.Hour)} {
		if err := facts.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: ws, HostID: hosts[name].Metadata.ID, CollectedAt: at, OSPlatform: "linux", Architecture: "amd64", LogicalCPUs: 1}); err != nil {
			t.Fatal(err)
		}
	}
	// operation creates a capability Operation on one Host; a final state
	// stands in for the worker having run it.
	operation := func(name string, actor resource.ActorRef, createdAt time.Time, finished bool, capability ...string) {
		t.Helper()
		host := hosts[name]
		op, err := resource.NewCapabilityOperation(ws, actor, resource.OperationSpec{
			Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
				DisplayName: host.Metadata.Name, AccessProfileID: profile.ID, AccessProfileRevision: revision.Revision}},
			Capability: &resource.CapabilitySpec{Name: append(capability, "system.facts")[0], TimeoutSeconds: 30}}, createdAt)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.Operations.CreateOperation(ctx, op); err != nil {
			t.Fatal(err)
		}
		if finished {
			if _, err := f.raw(t).ExecContext(ctx, f.pick(`UPDATE operations SET state = 'Failed' WHERE id = ?`,
				`UPDATE operations SET state = 'Failed' WHERE id = $1`), string(op.ID)); err != nil {
				t.Fatal(err)
			}
		}
	}
	operation("waiting", resource.ActorRef{}, now.Add(-3*time.Hour), false) // unfinished, however old
	operation("recent", resource.ActorRef{}, now.Add(-time.Minute), true)   // already tried in this interval
	operation("old", resource.ActorRef{}, now.Add(-2*time.Hour), true)      // tried an interval ago
	operation("manual", resource.ActorRef{UserID: owner.ID}, now, false)    // a person's run is not a refresh
	// An inventory refresh is not a fact refresh, nor the other way round.
	operation("missing", resource.ActorRef{}, now, false, "system.packages")
	if err := f.stores.Agents.RevokeAgent(ctx, agents["revoked"], now); err != nil {
		t.Fatal(err)
	}

	list := func(unbound bool) []string {
		t.Helper()
		var got []string
		var after resource.HostKey
		var previous resource.ID
		for {
			page, err := due.ListHostsDueForFacts(ctx, cutoff, unbound, after, 2)
			if err != nil {
				t.Fatal(err)
			}
			for _, host := range page {
				if host.WorkspaceID != ws || host.ID <= previous {
					t.Fatalf("key %+v out of order after %s", host, previous)
				}
				previous = host.ID
				name := names[host.ID]
				if host.AgentBound != (name != "unbound" && name != "revoked") {
					t.Fatalf("%s: AgentBound = %v", name, host.AgentBound)
				}
				got = append(got, name)
			}
			if len(page) < 2 {
				break
			}
			after = page[len(page)-1].HostKey
		}
		slices.Sort(got)
		return got
	}
	if got, want := list(false), []string{"manual", "missing", "old", "stale"}; !slices.Equal(got, want) {
		t.Fatalf("Hosts due = %v, want %v", got, want)
	}
	if got, want := list(true), []string{"manual", "missing", "old", "revoked", "stale", "unbound"}; !slices.Equal(got, want) {
		t.Fatalf("Hosts due with unbound = %v, want %v", got, want)
	}
	// The inventory refresh: only bound agents that offer system.packages,
	// with its own earlier operations.
	inventories := f.stores.Operations.(resource.HostPackagesRepository)
	if err := inventories.SaveHostPackages(ctx, resource.HostPackages{WorkspaceID: ws, HostID: hosts["fresh"].Metadata.ID, CollectedAt: now,
		Manager: "rpm", Packages: []resource.HostPackage{{Name: "bash", Version: "5"}}}); err != nil {
		t.Fatal(err)
	}
	packagesDue := func() []string {
		t.Helper()
		page, err := inventories.ListHostsDueForPackages(ctx, cutoff, resource.HostKey{}, 100)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, host := range page {
			got = append(got, names[host.ID])
		}
		slices.Sort(got)
		return got
	}
	// "missing" has an unfinished inventory refresh; facts operations do not
	// hold back the others.
	if got, want := packagesDue(), []string{"manual", "old", "recent", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("Hosts due for packages = %v, want %v", got, want)
	}
	operation("old", resource.ActorRef{}, now.Add(-time.Minute), true, "system.packages")
	if got, want := packagesDue(), []string{"manual", "recent", "waiting"}; !slices.Equal(got, want) {
		t.Fatalf("Hosts due for packages after a try = %v, want %v", got, want)
	}
	if _, err := inventories.ListHostsDueForPackages(ctx, cutoff, resource.HostKey{}, 0); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("limit 0: %v", err)
	}
	for _, bad := range []int{0, 1001} {
		if _, err := due.ListHostsDueForFacts(ctx, cutoff, false, resource.HostKey{}, bad); !errors.Is(err, resource.ErrInvalidResource) {
			t.Fatal(fmt.Errorf("limit %d: %w", bad, err))
		}
	}
}
