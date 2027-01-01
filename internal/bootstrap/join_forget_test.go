package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/jobs/joinforget"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store"
)

// forgetSetup drives the job that forgets servers that are gone, with a clock
// of its own and probe results written as the Host controller writes them.
type forgetSetup struct {
	joinSetup
	stores *store.Stores
	job    *joinforget.Sweeper
	now    time.Time
	// answers says what the probe of a host finds; a host without an entry is
	// not probed.
	answers map[string]resource.Condition
	// checks is what the job finds when it asks; a pass fills it from answers.
	checks *fakeChecks
}

func reachable(status resource.ConditionStatus, reason string) resource.Condition {
	return resource.Condition{Type: "Reachable", Status: status, Reason: reason}
}

var (
	answering = reachable(resource.ConditionTrue, "Reachable")
	silent    = reachable(resource.ConditionFalse, "ConnectionTimedOut")
)

// pass moves the clock, probes the hosts and runs the job once.
func (f *forgetSetup) pass(after time.Duration) {
	t := f.c.t
	t.Helper()
	f.now = f.now.Add(after)
	f.checks.mu.Lock()
	clear(f.checks.found)
	for name, condition := range f.answers {
		f.checks.found[name] = resource.HostObservation{Conditions: []resource.Condition{condition}}
	}
	f.checks.mu.Unlock()
	for name, host := range f.hosts() {
		condition, probed := f.answers[name]
		if !probed {
			continue
		}
		id := resource.ID(host.Metadata.ID)
		current, err := f.stores.ResourceHosts.GetHost(context.Background(), domain.DefaultWorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		observeHost(t, f.stores, resource.ObserveHostCommand{
			WorkspaceID: domain.DefaultWorkspaceID, ID: id, ExpectedGeneration: current.Metadata.Generation,
			Phase: resource.HostActive, Conditions: []resource.Condition{condition}, Now: f.now,
		})
	}
	if err := f.job.At(context.Background(), f.now); err != nil {
		t.Fatal(err)
	}
}

// observeHost stores a probe result as the Control Manager does: PostgreSQL
// takes it only from the holder of the host's lease.
func observeHost(t *testing.T, stores *store.Stores, command resource.ObserveHostCommand) {
	t.Helper()
	ctx := context.Background()
	err := stores.ResourceHosts.ObserveHost(ctx, command)
	if errors.Is(err, resource.ErrLeaseRequired) {
		lease, ok, acquireErr := stores.ResourceLeases.AcquireResourceLease(ctx, resource.Lease{
			Kind: "host", WorkspaceID: command.WorkspaceID, ID: string(command.ID), Owner: "test"}, time.Now(), time.Minute)
		if acquireErr != nil || !ok {
			t.Fatalf("acquire the host's lease = %v, %v", ok, acquireErr)
		}
		defer func() { _ = stores.ResourceLeases.ReleaseResourceLease(ctx, lease) }()
		err = stores.ResourceHosts.ObserveHost(resource.WithLeaseFence(ctx, lease.Fence()), command)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func newForgetSetup(t *testing.T, engine bootconfig.DatabaseEngine) *forgetSetup {
	t.Helper()
	checks := &fakeChecks{found: map[string]resource.HostObservation{}}
	s, _ := joinServer(t, engine)
	stores, err := openStores(context.Background(), *s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	job, err := joinforget.New(joinforget.Stores{Joined: stores.Agents, Hosts: stores.ResourceHosts, InOneStep: stores.InOneStep}, checks, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return &forgetSetup{joinSetup: s, stores: stores, job: job, now: time.Now().UTC().Add(time.Minute), answers: map[string]resource.Condition{}, checks: checks}
}

func (f *forgetSetup) add(token joinTokenAnswer, name, address string) {
	t := f.c.t
	t.Helper()
	key, _ := hostKey(t)
	if got := f.join(address, "", map[string]any{"token": token.Token, "name": name, "hostKeys": []string{key}}); got.status != http.StatusCreated {
		t.Fatalf("join %s = %d %s", name, got.status, got.body)
	}
}

func (f *forgetSetup) there(names ...string) {
	t := f.c.t
	t.Helper()
	hosts := f.hosts()
	for _, name := range names {
		if _, ok := hosts[name]; !ok {
			t.Fatalf("%s is gone, hosts: %v", name, hosts)
		}
	}
}

func (f *forgetSetup) gone(names ...string) {
	t := f.c.t
	t.Helper()
	hosts := f.hosts()
	for _, name := range names {
		if _, ok := hosts[name]; ok {
			t.Fatalf("%s is still there", name)
		}
	}
}

const tick = 15 * time.Minute

func TestForgetServersThatAreGone(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		forgetting := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		keeping := f.token("keeping", nil)
		f.add(forgetting, "gone", "203.0.113.1")
		f.add(forgetting, "answers", "203.0.113.2")
		f.add(forgetting, "refuses-login", "203.0.113.3")
		f.add(forgetting, "unknown", "203.0.113.4")
		f.add(forgetting, "not-probed", "203.0.113.5")
		f.add(keeping, "kept", "203.0.113.6")
		f.c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", f.owner, map[string]any{"name": "by-hand", "spec": map[string]any{
			"presence": "Managed", "accessProfileId": f.profile, "accessTarget": map[string]any{"endpoint": "203.0.113.7:22"}}}, http.StatusCreated, nil)
		f.answers = map[string]resource.Condition{"gone": silent, "answers": answering, "kept": silent, "by-hand": silent,
			"refuses-login": reachable(resource.ConditionFalse, "AuthenticationFailed"),
			"unknown":       reachable(resource.ConditionUnknown, "ProbeOverdue")}

		f.pass(0) // the watch starts
		for range 3 {
			f.pass(tick)
		}
		f.there("gone", "answers", "refuses-login", "unknown", "not-probed", "kept", "by-hand")
		f.pass(tick)
		f.gone("gone")
		f.there("answers", "refuses-login", "unknown", "not-probed", "kept", "by-hand")

		// The audit trail says why it went.
		var events []struct {
			Details map[string]string `json:"details"`
		}
		f.c.mustJSON(http.MethodGet, "/api/v1/audit/events?action=resource_host.forgotten", f.owner, nil, http.StatusOK, &events)
		if len(events) != 1 || events[0].Details["name"] != "gone" || events[0].Details["token_name"] != "forgetting" ||
			events[0].Details["unanswered"] != "1h0m0s" {
			t.Fatalf("audit = %+v", events)
		}

		// One answer starts the count anew.
		f.answers["answers"] = silent
		for range 3 {
			f.pass(tick)
		}
		f.answers["answers"] = answering
		f.pass(tick)
		f.answers["answers"] = silent
		for range 3 {
			f.pass(tick)
		}
		f.there("answers")
		f.pass(tick)
		f.gone("answers")
	})
}

// Time counts only while Machinarchy itself was running and asking.
func TestAServerThatWasOffForgetsNobody(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		f.add(f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600}), "quiet", "203.0.113.1")
		f.add(f.token("witness", nil), "witness", "203.0.113.9")
		f.answers["quiet"], f.answers["witness"] = silent, answering
		f.pass(0)
		for range 3 {
			f.pass(tick)
		}
		// A week later, with the result of before the stop still stored.
		delete(f.answers, "quiet")
		f.pass(7 * 24 * time.Hour)
		f.there("quiet")
		f.pass(tick)
		f.there("quiet")
		// The host is asked again and still silent: only the time since the
		// start counts, on top of what was seen before.
		f.answers["quiet"] = silent
		f.pass(tick)
		f.gone("quiet")
	})
}

func TestForgetAfterIsChecked(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		for _, seconds := range []int{-1, 3599, 91 * 24 * 3600} {
			s.c.mustJSON(http.MethodPost, "/api/v1/agents/join-tokens", s.owner,
				map[string]any{"name": "web", "accessProfileId": s.profile, "maxHosts": 1, "forgetAfterSeconds": seconds}, http.StatusBadRequest, nil)
		}
		var made struct {
			ForgetAfterSeconds int `json:"forgetAfterSeconds"`
		}
		s.c.mustJSON(http.MethodPost, "/api/v1/agents/join-tokens", s.owner,
			map[string]any{"name": "web", "accessProfileId": s.profile, "maxHosts": 1, "forgetAfterSeconds": 7 * 24 * 3600}, http.StatusCreated, &made)
		if made.ForgetAfterSeconds != 7*24*3600 {
			t.Fatalf("made = %+v", made)
		}
	})
}

// When no SSH host answers, the fault may be Machinarchy's own network:
// nothing is counted and nothing is forgotten.
func TestForgetNothingWhileNoHostAnswers(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		token := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		f.add(token, "one", "203.0.113.1")
		f.add(token, "two", "203.0.113.2")
		f.answers = map[string]resource.Condition{"one": silent, "two": silent}
		for range 12 {
			f.pass(tick)
		}
		f.there("one", "two")

		// Another host answers: the network works, and the count starts.
		f.add(f.token("witness", nil), "witness", "203.0.113.9")
		f.answers["witness"] = answering
		for range 3 {
			f.pass(tick)
		}
		f.there("one", "two")
		f.pass(tick)
		f.gone("one", "two")
	})
}

// The job asks the host itself at the time of the pass: a stored probe, however
// old or new, decides nothing.
func TestForgetAsksTheHostAfresh(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		token := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		f.add(token, "answers-now", "203.0.113.1")
		f.add(token, "silent-now", "203.0.113.2")
		f.add(f.token("witness", nil), "witness", "203.0.113.9")
		stored := storedProbes(t, f.joinSetup)
		stored("answers-now", silent)
		stored("silent-now", answering)
		stored("witness", answering)
		// No pass stores anything: with a long check interval the probes are old.
		f.checks.silent("silent-now")
		f.checks.set("answers-now", "SSHVerified", "Reachable", resource.ConditionTrue)
		f.checks.set("witness", "SSHVerified", "Reachable", resource.ConditionTrue)
		for range 5 {
			f.now = f.now.Add(tick)
			if err := f.job.At(context.Background(), f.now); err != nil {
				t.Fatal(err)
			}
		}
		f.gone("silent-now")
		f.there("answers-now")
	})
}

// When most watched hosts are silent, a part of the network may be down: the
// others answering does not make it safe to remove them.
func TestForgetNothingWhileMostWatchedHostsAreSilent(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		token := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		for i, name := range []string{"one", "two", "three", "four"} {
			f.add(token, name, fmt.Sprintf("203.0.113.%d", i+1))
		}
		f.answers = map[string]resource.Condition{"one": silent, "two": silent, "three": silent, "four": answering}
		for range 12 {
			f.pass(tick)
		}
		f.there("one", "two", "three", "four")

		// Half is not most: the silent ones are counted again.
		f.answers["three"] = answering
		for range 3 {
			f.pass(tick)
		}
		f.there("one", "two")
		f.pass(tick)
		f.gone("one", "two")
		f.there("three", "four")
	})
}

// A host whose check says nothing, such as one whose agent was revoked, is
// neither silent nor there: it does not make the silent ones fewer than most.
func TestForgetCountsNoHostThatSaysNothing(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		token := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		for i := range 3 {
			silentHost, revoked := fmt.Sprintf("silent-%d", i), fmt.Sprintf("revoked-%d", i)
			f.add(token, silentHost, fmt.Sprintf("203.0.113.%d", i+1))
			f.add(token, revoked, fmt.Sprintf("203.0.113.%d", i+11))
			f.answers[silentHost], f.answers[revoked] = silent, reachable(resource.ConditionFalse, "AgentNotEnrolled")
		}
		f.add(f.token("witness", nil), "witness", "203.0.113.99")
		f.answers["witness"] = answering
		for range 6 {
			f.pass(tick)
		}
		f.there("silent-0", "silent-1", "silent-2", "revoked-0", "revoked-1", "revoked-2")
	})
}

// An SSH host is dialed and an agent calls in, so neither shows that the way of
// the other works.
func TestForgetNeedsAWitnessReachedTheSameWay(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		f := newForgetSetup(t, engine)
		token := f.token("forgetting", map[string]any{"forgetAfterSeconds": 3600})
		f.add(token, "ssh", "203.0.113.1")
		f.add(token, "agent", "203.0.113.2")
		f.add(f.token("witness", nil), "witness", "203.0.113.9")
		agentSilent := reachable(resource.ConditionFalse, "AgentDisconnected")
		for name, answers := range map[string]map[string]resource.Condition{
			"an SSH host for an agent": {"ssh": answering, "agent": agentSilent, "witness": answering},
			"an agent for an SSH host": {"ssh": silent, "agent": reachable(resource.ConditionTrue, "AgentConnected"),
				"witness": reachable(resource.ConditionTrue, "AgentOnTwoMachines")},
		} {
			f.answers = answers
			for range 6 {
				f.pass(tick)
			}
			t.Log(name)
			f.there("ssh", "agent", "witness")
		}

		// An agent with a wrong clock is there: it is refused, not silent.
		f.answers = map[string]resource.Condition{"ssh": answering, "agent": agentSilent, "witness": reachable(resource.ConditionFalse, "AgentClockWrong")}
		for range 3 {
			f.pass(tick)
		}
		f.there("agent")
		f.pass(tick)
		f.gone("agent")
		f.there("ssh", "witness")
	})
}
