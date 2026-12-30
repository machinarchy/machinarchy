package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"math"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testAgentClock: a wrong clock is written only for an agent that cannot renew
// any more, so a captured renewal sent again says nothing about a working one,
// and at most once a minute.
func testAgentClock(t *testing.T, f *fixture) {
	ctx, start := context.Background(), time.Now().UTC().Truncate(time.Second)
	secret, token, err := resource.NewEnrollmentToken("", time.Hour, f.member(t, "alice", "owner").ID, start)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Agents.CreateEnrollmentToken(ctx, token); err != nil {
		t.Fatal(err)
	}
	seed := sha256.Sum256([]byte("clock"))
	const id = "agent-clock"
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", OS: "linux", Architecture: "amd64",
		Capabilities: []string{}, PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0",
		LeaseExpiresAt: start.Add(time.Minute), RegisteredAt: start, LastSeenAt: start}, "r1", resource.Enrollment{TokenHash: resource.HashEnrollmentToken(secret)}); err != nil {
		t.Fatal(err)
	}
	record := func(off time.Duration, at time.Time) (time.Duration, time.Time) {
		t.Helper()
		if err := f.stores.Agents.RecordAgentClock(ctx, id, off, at); err != nil {
			t.Fatal(err)
		}
		agent, err := f.stores.Agents.GetAgent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if agent.ClockOffAt == nil {
			return agent.ClockOff, time.Time{}
		}
		return agent.ClockOff, *agent.ClockOffAt
	}
	if off, _ := record(time.Hour, start.Add(30*time.Second)); off != 0 {
		t.Fatalf("written for an agent that still renews: %s", off)
	}
	first := start.Add(2 * time.Minute)
	if off, at := record(-5*time.Minute, first); off != -5*time.Minute || !at.Equal(first) {
		t.Fatalf("written = %s at %s", off, at)
	}
	if off, at := record(-7*time.Minute, first.Add(59*time.Second)); off != -5*time.Minute || !at.Equal(first) {
		t.Fatalf("written twice in a minute: %s at %s", off, at)
	}
	if off, _ := record(-7*time.Minute, first.Add(61*time.Second)); off != -7*time.Minute {
		t.Fatalf("not written after a minute: %s", off)
	}
	// A distance that does not fit the column is written as the largest that does.
	for i, test := range []struct {
		off  time.Duration
		want time.Duration
	}{{math.MaxInt64, math.MaxInt32 * time.Second}, {math.MinInt64, math.MinInt32 * time.Second}} {
		if off, _ := record(test.off, first.Add(time.Duration(i+2)*2*time.Minute)); off != test.want {
			t.Fatalf("an unbounded distance was written as %s, want %s", off, test.want)
		}
	}
}
