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
		"a passed-over lease counts once":         {[]string{"a:L0", "a:L0", "a:L1", "a:L1", "a:L1"}, 0, 0},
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
			var marks []string
			for i, step := range test.steps {
				now := start.Add(time.Duration(i+1) * every)
				if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, NamedLeaseID: step[2:], SharedWindow: 2 * time.Minute,
					Address: address[step[:1]], OnMark: func(at, other string) { marks = append(marks, at+" "+other) }, LeaseID: fmt.Sprintf("L%d", i+1), ExpiresAt: now.Add(time.Minute), Now: now}); err != nil {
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
			// Every naming of a passed-over lease is told, also the one that
			// proves nothing yet.
			if want, ok := map[string]int{"one machine": 0, "an answer was lost": 0, "an old request arrived after its repeat": 1,
				"two late requests, far apart": 2, "two machines": 3}[name]; ok && len(marks) != want {
				t.Fatalf("marks = %v, want %d", marks, want)
			}
			if name == "two machines" && marks[0] != address["a"]+" "+address["b"] {
				t.Fatalf("first mark = %q", marks[0])
			}
		})
	}
}

// testAgentManyCopies: machines in a fixed order each pass over the others'
// leases, so more than one passed-over lease has to be remembered. That is
// bounded: a lease that 32 renewals followed is forgotten.
func testAgentManyCopies(t *testing.T, f *fixture) {
	ctx := context.Background()
	start := time.Now().UTC().Truncate(time.Microsecond)
	for machines, want := range map[int]bool{2: true, 3: true, 4: true, 33: true, 34: false} {
		t.Run(fmt.Sprintf("%d machines", machines), func(t *testing.T) {
			seed := sha256.Sum256(fmt.Appendf(nil, "copies-%d", machines))
			id := fmt.Sprintf("agent-%x", seed[:12])
			leaseID := func(i int) string { return fmt.Sprintf("lease-%024d", i) }
			if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", OS: "linux", Architecture: "amd64",
				PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: leaseID(0), LeaseExpiresAt: start.Add(time.Minute),
				RegisteredAt: start, LastSeenAt: start}, "req-"+id, resource.Enrollment{Shared: true}); err != nil {
				t.Fatal(err)
			}
			held := make([]string, machines)
			for i := range held {
				held[i] = leaseID(0)
			}
			for i := range 4 * machines {
				now := start.Add(time.Duration(i+1) * 15 * time.Second / time.Duration(machines))
				machine := i % machines
				if err := f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, NamedLeaseID: held[machine],
					SharedWindow: 2 * time.Minute, LeaseID: leaseID(i + 1), ExpiresAt: now.Add(time.Minute), Now: now}); err != nil {
					t.Fatal(err)
				}
				held[machine] = leaseID(i + 1)
			}
			got, err := f.stores.Agents.GetAgent(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			if (got.SharedSince != nil) != want {
				t.Fatalf("shared since %v, want shared %v", got.SharedSince, want)
			}
		})
	}
}
