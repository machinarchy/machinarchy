package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

// testAgentLeaseEnds: the Hosts of agents whose lease ended in a time are
// found, and only a renewal after the lease ran out asks for a check of the
// Host.
func testAgentLeaseEnds(t *testing.T, f *fixture) {
	ctx, w := context.Background(), newHostWork(t, f)
	owner, start := f.member(t, "alice", domain.RoleOwner), time.Now().UTC().Truncate(time.Second)
	host := w.hosts[0].Metadata.ID
	secret, token, err := resource.NewEnrollmentToken("", time.Hour, owner.ID, start)
	if err != nil {
		t.Fatal(err)
	}
	token.HostID = string(host)
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("lease-end"))
	const id = "agent-lease-end"
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", OS: "linux", Architecture: "amd64",
		Capabilities: []string{}, PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0",
		LeaseExpiresAt: start.Add(time.Minute), RegisteredAt: start, LastSeenAt: start}, "r1", resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret)}); err != nil {
		t.Fatal(err)
	}
	ended := func(after, until time.Time) []resource.HostKey {
		t.Helper()
		keys, err := f.stores.Agents.HostsWithEndedAgentLease(ctx, after, until)
		if err != nil {
			t.Fatal(err)
		}
		return keys
	}
	want := []resource.HostKey{{WorkspaceID: w.ws, ID: host}}
	if got := ended(time.Time{}, start.Add(30*time.Second)); len(got) != 0 {
		t.Fatalf("a live lease = %v", got)
	}
	if got := ended(time.Time{}, start.Add(2*time.Minute)); !slices.Equal(got, want) {
		t.Fatalf("an ended lease = %v", got)
	}
	if got := ended(start.Add(90*time.Second), start.Add(2*time.Minute)); len(got) != 0 {
		t.Fatalf("a lease that ended before the time asked for = %v", got)
	}

	// The checks of the host that were asked for because its agent came back.
	claims := 0
	asked := func() (n int) {
		t.Helper()
		claims++
		claimed, err := f.stores.Outbox.Claim(ctx, eventing.ConsumerControlManager, fmt.Sprint("reader-", claims), time.Now().UTC().Add(time.Hour*time.Duration(claims)), time.Minute, 256)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range claimed {
			if event.Envelope.Subject.ID == host && strings.Contains(string(event.Envelope.Data), "agent-reconnected") {
				n++
			}
		}
		return n
	}
	renew := func(at time.Time) {
		t.Helper()
		if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, LeaseID: at.Format(time.RFC3339),
			ExpiresAt: at.Add(time.Minute), Now: at}); err != nil {
			t.Fatal(err)
		}
	}
	renew(start.Add(10 * time.Second))
	if n := asked(); n != 0 {
		t.Fatalf("a renewal in time asked for %d checks", n)
	}
	renew(start.Add(5 * time.Minute))
	if n := asked(); n != 1 {
		t.Fatalf("a reconnect asked for %d checks", n)
	}
	if err := f.stores.Agents.RevokeAgent(ctx, id, start.Add(6*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if got := ended(time.Time{}, start.Add(time.Hour)); len(got) != 0 {
		t.Fatalf("a revoked agent = %v", got)
	}
}
