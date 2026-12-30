package store_test

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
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
					SharedWindow: 2 * time.Minute, RequestID: fmt.Sprintf("renew-%d", i), LeaseID: leaseID(i + 1), ExpiresAt: now.Add(time.Minute), Now: now}); err != nil {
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

// testAgentRepeatedRenewal: a renewal that is sent again, by whoever read it,
// is ignored: it extends no lease and marks nothing (161.10).
func testAgentRepeatedRenewal(t *testing.T, f *fixture) {
	ctx := context.Background()
	other, err := store.Open(ctx, f.cfg) // a second server
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = other.Close() })
	start := time.Now().UTC().Truncate(time.Microsecond)
	seed := sha256.Sum256([]byte("repeated"))
	id := fmt.Sprintf("agent-%x", seed[:12])
	leaseID := func(i int) string { return fmt.Sprintf("lease-%024d", i) }
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", OS: "linux", Architecture: "amd64",
		PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: leaseID(0), LeaseExpiresAt: start.Add(time.Minute),
		RegisteredAt: start, LastSeenAt: start}, "req-"+id, resource.Enrollment{Shared: true}); err != nil {
		t.Fatal(err)
	}
	// request i names the lease of request i-1.
	request := func(i int, at time.Duration) resource.RenewAgentLeaseCommand {
		return resource.RenewAgentLeaseCommand{AgentID: id, RequestID: fmt.Sprintf("renew-%d", i), NamedLeaseID: leaseID(i - 1),
			LeaseID: leaseID(i), ExpiresAt: start.Add(at + time.Minute), Now: start.Add(at), SharedWindow: 2 * time.Minute, Address: "198.51.100.1"}
	}
	read := func() *resource.Agent {
		t.Helper()
		got, err := f.stores.Agents.GetAgent(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	renew := func(agents resource.AgentStore, cmd resource.RenewAgentLeaseCommand) {
		t.Helper()
		if err := agents.RenewAgentLease(ctx, cmd); err != nil {
			t.Fatal(err)
		}
	}
	repeat := func(agents resource.AgentStore, i int, at time.Duration) {
		t.Helper()
		before := read()
		cmd := request(i, at)
		cmd.LeaseID, cmd.Address = fmt.Sprintf("lease-%023dx", i), "203.0.113.9"
		if err := agents.RenewAgentLease(ctx, cmd); !errors.Is(err, resource.ErrRenewalRepeated) {
			t.Fatalf("a repeat of request %d = %v, want ErrRenewalRepeated", i, err)
		}
		if after := read(); after.LeaseID != before.LeaseID || !after.LeaseExpiresAt.Equal(before.LeaseExpiresAt) ||
			after.Address != before.Address || after.SharedSince != nil {
			t.Fatalf("a repeat of request %d changed the agent: %+v, was %+v", i, after, before)
		}
	}

	renew(f.stores.Agents, request(1, 15*time.Second))
	renew(f.stores.Agents, request(2, 30*time.Second))
	repeat(f.stores.Agents, 1, 31*time.Second)
	renew(f.stores.Agents, request(3, 45*time.Second))
	repeat(other.Agents, 2, 46*time.Second) // it arrives at the other server
	renew(other.Agents, request(4, 60*time.Second))

	// The same message at both servers at once: one of the two takes it.
	var wait sync.WaitGroup
	results := make([]error, 2)
	for i, agents := range []resource.AgentStore{f.stores.Agents, other.Agents} {
		wait.Add(1)
		go func() {
			defer wait.Done()
			results[i] = agents.RenewAgentLease(ctx, request(5, 75*time.Second))
		}()
	}
	wait.Wait()
	if (results[0] == nil) == (results[1] == nil) || !errors.Is(errors.Join(results...), resource.ErrRenewalRepeated) {
		t.Fatalf("one message at two servers = %v", results)
	}

	// The request that opens a stream is kept with the renewals: it is taken
	// once, as one or as the other.
	taken := func(requestID string) error { return other.Agents.TakeStreamOpen(ctx, id, requestID) }
	if err := taken("open-1"); err != nil {
		t.Fatal(err)
	}
	for _, requestID := range []string{"open-1", "renew-5"} {
		if err := taken(requestID); !errors.Is(err, resource.ErrRenewalRepeated) {
			t.Fatalf("a stream open with %s again = %v", requestID, err)
		}
	}
	asRenewal := request(6, 80*time.Second)
	asRenewal.RequestID = "open-1"
	if err := f.stores.Agents.RenewAgentLease(ctx, asRenewal); !errors.Is(err, resource.ErrRenewalRepeated) {
		t.Fatalf("a stream open sent as a renewal = %v", err)
	}

	// 128 are remembered: more than the renewals of 4 minutes at the shortest
	// heartbeat, which is as long as a message can be sent again, and the
	// streams an agent opens meanwhile.
	for i := 6; i <= 144; i++ {
		renew(f.stores.Agents, request(i, time.Duration(i)*15*time.Second))
	}
	at := 145 * 15 * time.Second
	repeat(f.stores.Agents, 17, at)
	var kept string
	if err := f.stores.DB.QueryRowContext(ctx, `SELECT renewal_ids FROM agents WHERE id = '`+id+`'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if len(kept) != 128*17+1 {
		t.Fatalf("renewal_ids has %d characters", len(kept))
	}

	// After the lease ran out, a repeat is no reconnect of its host.
	ws := domain.DefaultWorkspaceID
	now := time.Now().UTC()
	profile, revision, err := resource.NewAccessProfile(ws, "repeat-agents", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true},
		f.member(t, "repeat-owner", domain.RoleOwner).ID, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	host, err := resource.NewHost(ws, 0, "repeat-host", nil, resource.HostSpec{AccessProfileID: profile.ID}, now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.stores.ResourceHosts.CreateHost(ctx, host); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, fmt.Sprintf(`INSERT INTO agent_host_bindings (host_id, workspace_id, agent_id, token_id, bound_at_ns)
		VALUES ('%s', %d, '%s', 'token', 1)`, host.Metadata.ID, ws, id)); err != nil {
		t.Fatal(err)
	}
	reconnects := func() (count int) {
		t.Helper()
		if err := f.stores.DB.QueryRowContext(ctx, fmt.Sprintf(`SELECT COUNT(*) FROM config_host_events WHERE host_id = '%s'`, host.Metadata.ID)).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	before := reconnects()
	later := time.Hour
	repeat(f.stores.Agents, 144, later)
	if got := reconnects(); got != before {
		t.Fatalf("a repeat was recorded as a reconnect: %d events, had %d", got, before)
	}
	renew(f.stores.Agents, request(145, later+time.Second))
	if reconnects() == 0 {
		t.Fatal("a renewal after the lease ran out was not recorded")
	}
}

// testAgentSharedIdentityIsRecorded: the state, its audit event and the check
// of the Host are written together or not at all (161.12).
func testAgentSharedIdentityIsRecorded(t *testing.T, f *fixture) {
	ctx := context.Background()
	start := time.Now().UTC().Truncate(time.Microsecond)
	seed := sha256.Sum256([]byte("recorded"))
	id := fmt.Sprintf("agent-%x", seed[:12])
	if _, err := f.stores.Agents.RegisterAgent(ctx, resource.Agent{ID: id, Hostname: "web-01", OS: "linux", Architecture: "amd64",
		PublicKey: ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), LeaseID: "L0", LeaseExpiresAt: start.Add(time.Minute),
		RegisteredAt: start, LastSeenAt: start}, "req-"+id, resource.Enrollment{Shared: true}); err != nil {
		t.Fatal(err)
	}
	renew := func(step int, named string) error {
		now := start.Add(time.Duration(step) * 7 * time.Second)
		return f.stores.Agents.RenewAgentLease(ctx, resource.RenewAgentLeaseCommand{AgentID: id, RequestID: fmt.Sprintf("renew-%d", step),
			NamedLeaseID: named, LeaseID: fmt.Sprintf("L%d", step), ExpiresAt: now.Add(time.Minute), Now: now, SharedWindow: 2 * time.Minute})
	}
	count := func(query string) (n int) {
		t.Helper()
		if err := f.stores.DB.QueryRowContext(ctx, query).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	audits := `SELECT COUNT(*) FROM audit_events WHERE action = 'agent.shared_identity'`
	everything := `SELECT COUNT(*) FROM audit_events`
	written := count(everything)
	// Two machines: the second mark, at step 4, is the one that proves it.
	for step, named := range []string{"L0", "L0", "L1"} {
		if err := renew(step+1, named); err != nil {
			t.Fatal(err)
		}
	}
	if got := count(everything); got != written {
		t.Fatalf("ordinary renewals wrote %d audit events", got-written)
	}
	exec := func(statement string) {
		t.Helper()
		if _, err := f.stores.DB.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	exec(`ALTER TABLE audit_events RENAME TO audit_events_away`)
	err := renew(4, "L2")
	exec(`ALTER TABLE audit_events_away RENAME TO audit_events`)
	if err == nil {
		t.Fatal("a renewal whose audit event failed was taken")
	}
	agent, err := f.stores.Agents.GetAgent(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if agent.SharedSince != nil || agent.LeaseID != "L3" {
		t.Fatalf("shared since %v with lease %s, want neither written", agent.SharedSince, agent.LeaseID)
	}
	// The machine sends its next renewal, and that one records it.
	if err := renew(5, "L2"); err != nil {
		t.Fatal(err)
	}
	if agent, err = f.stores.Agents.GetAgent(ctx, id); err != nil || agent.SharedSince == nil || count(audits) != 1 {
		t.Fatalf("shared since %v, %d audit events, %v", agent.SharedSince, count(audits), err)
	}
}
