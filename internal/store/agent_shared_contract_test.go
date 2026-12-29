package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testAgentSharedIdentity: which lease a renewal names tells one machine that
// lost an answer, or came back with an old state, from two machines.
func testAgentSharedIdentity(t *testing.T, f *fixture) {
	ctx := context.Background()
	start := time.Now().UTC().Truncate(time.Microsecond)
	address := map[string]string{"a": "198.51.100.1", "b": "203.0.113.9"}
	for name, test := range map[string]struct {
		steps  []string      // "who:lease it names"; each gets the lease "LN" of its step
		shared int           // the step from which the identity is shared, 0 for never
		every  time.Duration // between two steps, 7 s when 0
	}{
		"one machine":                             {[]string{"a:L0", "a:L1", "a:L2", "a:L3"}, 0, 0},
		"an answer was lost":                      {[]string{"a:L0", "a:L0", "a:L2", "a:L3"}, 0, 0},
		"three answers in a row were lost":        {[]string{"a:L0", "a:L0", "a:L0", "a:L0", "a:L4", "a:L5"}, 0, 0},
		"back with an older state":                {[]string{"a:L0", "a:L1", "a:L2", "a:L0", "a:L4", "a:L5"}, 0, 0},
		"an old request arrived after its repeat": {[]string{"a:L0", "a:L0", "a:L1", "a:L3", "a:L4"}, 0, 0},
		"two late requests, far apart":            {[]string{"a:L0", "a:L0", "a:L1", "a:L3", "a:L3", "a:L4", "a:L6"}, 0, time.Minute},
		"the server's database was restored":      {[]string{"a:L7", "a:L1", "a:L2", "a:L3"}, 0, 0},
		"two machines":                            {[]string{"a:L0", "b:L0", "a:L1", "b:L2", "a:L3"}, 4, 0},
		"two machines, one renews twice":          {[]string{"a:L0", "b:L0", "b:L2", "a:L1", "a:L4", "b:L3"}, 6, 0},
		"a copy of an older state":                {[]string{"a:L0", "a:L1", "a:L2", "b:L1", "a:L3", "b:L4"}, 6, 0},
	} {
		t.Run(name, func(t *testing.T) {
			every := test.every
			if every == 0 {
				every = 7 * time.Second
			}
			seed := sha256.Sum256([]byte(name))
			id := fmt.Sprintf("agent-%x", seed[:12])
			agent := resource.Agent{ID: id, Hostname: "web-01", AgentVersion: "v0.13.5", OS: "linux", Architecture: "amd64",
				PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0", LeaseExpiresAt: start.Add(time.Minute), RegisteredAt: start, LastSeenAt: start, Address: address["a"]}
			if _, err := f.stores.Agents.RegisterAgent(ctx, agent, "req-"+id, resource.Enrollment{Shared: true}); err != nil {
				t.Fatal(err)
			}
			for i, step := range test.steps {
				now := start.Add(time.Duration(i+1) * every)
				if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, NamedLeaseID: step[2:], SharedWindow: 2 * time.Minute,
					Address: address[step[:1]], LeaseID: fmt.Sprintf("L%d", i+1), ExpiresAt: now.Add(time.Minute), Now: now}); err != nil {
					t.Fatal(err)
				}
				got, err := f.stores.Agents.GetAgent(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if want := test.shared != 0 && i+1 >= test.shared; (got.SharedSince != nil) != want {
					t.Fatalf("after step %d (%s): shared since %v, want shared %v", i+1, step, got.SharedSince, want)
				}
				// The message on the Host names where both machines are.
				if got.Address != address[step[:1]] {
					t.Fatalf("after step %d (%s): address %q", i+1, step, got.Address)
				}
				wantOther := ""
				if got.SharedSince != nil {
					wantOther = map[string]string{"a": address["b"], "b": address["a"]}[step[:1]]
				}
				if got.OtherAddress != wantOther {
					t.Fatalf("after step %d (%s): other address %q, want %q", i+1, step, got.OtherAddress, wantOther)
				}
			}
		})
	}
}
