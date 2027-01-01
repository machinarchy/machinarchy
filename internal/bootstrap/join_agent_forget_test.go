package bootstrap

import (
	"context"
	"crypto/ed25519"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/jobs/joinforget"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// agentForgetSetup drives the job that forgets hosts that are gone over the
// agents "gone" and "stays", with a clock of its own that starts now. Both are
// away at first.
type agentForgetSetup struct {
	agentJoinSetup
	token joinTokenAnswer
	keys  map[string]ed25519.PrivateKey
	ids   map[string]string
	job   *joinforget.Sweeper
	now   time.Time
	// checked, when set, runs after a host was checked.
	checked func(name string)
}

func newAgentForgetSetup(t *testing.T, engine bootconfig.DatabaseEngine) *agentForgetSetup {
	t.Helper()
	f := &agentForgetSetup{agentJoinSetup: newAgentJoinSetup(t, engine), keys: map[string]ed25519.PrivateKey{}, ids: map[string]string{}}
	f.token = f.agentJoinSetup.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
	for _, name := range []string{"gone", "stays"} {
		f.keys[name] = agentKey(t)
		got := f.register(f.keys[name], f.token.Token, name, "r1")
		if got.Error != nil {
			t.Fatalf("%s = %+v", name, got.Error)
		}
		f.ids[name] = got.AgentID
	}
	f.now = time.Now().UTC()
	f.away("gone", f.now)
	f.away("stays", f.now)
	checker, err := f.runtime.newAccessChecker()
	if err != nil {
		t.Fatal(err)
	}
	f.job, err = joinforget.New(joinforget.Stores{Joined: f.runtime.stores.Agents, Hosts: f.runtime.stores.ResourceHosts,
		InOneStep: f.runtime.stores.InOneStep}, hookedChecks{checker, f}, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// hookedChecks is the check of the server, with the hook of the setup after it.
type hookedChecks struct {
	joinforget.Checker
	setup *agentForgetSetup
}

func (h hookedChecks) ReconcileHost(ctx context.Context, host *resource.Host) (resource.HostObservation, error) {
	found, err := h.Checker.ReconcileHost(ctx, host)
	if h.setup.checked != nil {
		h.setup.checked(host.Metadata.Name)
	}
	return found, err
}

// pass runs the job, a tick later each time.
func (f *agentForgetSetup) pass(times int) {
	f.c.t.Helper()
	for range times {
		f.now = f.now.Add(tick)
		if err := f.job.At(context.Background(), f.now); err != nil {
			f.c.t.Fatal(err)
		}
	}
}

// away ends the lease of an agent that was last seen at seen. The check of the
// server compares leases with the real time.
func (f *agentForgetSetup) away(name string, seen time.Time) {
	f.c.t.Helper()
	f.lease(name, seen, time.Now().Add(-time.Hour))
}

// back gives the agent a lease.
func (f *agentForgetSetup) back(name string) {
	f.c.t.Helper()
	f.lease(name, f.now, time.Now().Add(time.Hour))
}

func (f *agentForgetSetup) lease(name string, seen, ends time.Time) {
	f.c.t.Helper()
	f.exec(`UPDATE agents SET last_seen_at = '` + sqldialect.Time(seen) + `', lease_expires_at = '` + sqldialect.Time(ends) +
		`' WHERE id = '` + f.ids[name] + `'`)
}

func (f *agentForgetSetup) want(when string, want ...string) {
	f.c.t.Helper()
	var names []string
	for name := range f.hosts() {
		names = append(names, name)
	}
	slices.Sort(names)
	if !slices.Equal(names, want) {
		f.c.t.Fatalf("%s: hosts = %v, want %v", when, names, want)
	}
}

// --forget-after removes the host of an agent that stays away, and only while
// other agents come in: else the gateway may be what is down.
func TestForgetAgentsThatAreGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newAgentForgetSetup(t, engine)
		f.pass(12)
		f.want("while no agent comes in", "gone", "stays")
		f.back("stays")
		// Until the agents had time to come back after a start, nothing counts.
		f.job.WaitForAgents(f.now.Add(4*tick + time.Second))
		f.pass(4)
		f.pass(3)
		f.want("too early", "gone", "stays")
		f.pass(1)
		f.want("an hour of silence", "stays")
		if got := f.register(f.keys["gone"], f.token.Token, "gone", "r2"); got.Error == nil {
			t.Error("the identity of a forgotten host is still good")
		}
	})
}

// An agent that comes in between the passes is not gone, though each pass finds
// it away: its silence starts when it was last seen.
func TestForgetNoAgentSeenBetweenThePasses(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newAgentForgetSetup(t, engine)
		f.back("stays")
		for range 8 {
			f.away("gone", f.now.Add(tick-5*time.Minute))
			f.pass(1)
		}
		f.want("seen five minutes before each pass", "gone", "stays")
		f.pass(3)
		f.want("silent for 50 minutes", "gone", "stays")

		// It counts as seen also when the pass itself can count nothing.
		f.away("stays", f.now)
		f.away("gone", f.now.Add(time.Minute))
		f.pass(1)
		f.back("stays")
		f.pass(3)
		f.want("silent for 59 minutes", "gone", "stays")
		f.pass(1)
		f.want("silent for over an hour", "stays")
	})
}

// An agent that comes back while the pass is still busy keeps its host and its
// identity.
func TestForgetNoAgentThatComesBackDuringThePass(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newAgentForgetSetup(t, engine)
		f.back("stays")
		f.pass(4)
		f.want("silent for 45 minutes", "gone", "stays")
		f.checked = func(name string) {
			if name != "gone" {
				return
			}
			if err := f.runtime.stores.Agents.RenewAgentLease(context.Background(), resource.RenewAgentLeaseCommand{AgentID: f.ids["gone"],
				LeaseID: "back", Now: f.now.Add(time.Second), ExpiresAt: f.now.Add(time.Minute)}); err != nil {
				t.Error(err)
			}
		}
		f.pass(1)
		f.checked = nil
		f.want("back after its check", "gone", "stays")
		if got := f.register(f.keys["gone"], f.token.Token, "gone", "r2"); got.Error != nil {
			t.Errorf("its identity = %+v", got.Error)
		}
		// Gone for good from then on, it is removed after the whole time.
		f.away("gone", f.now.Add(time.Second))
		f.pass(4)
		f.want("silent for just under an hour", "gone", "stays")
		f.pass(1)
		f.want("silent for over an hour", "stays")
	})
}
