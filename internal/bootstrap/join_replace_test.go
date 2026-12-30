package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/service"
)

// fakeChecks stands in for the check of a host that is made at the moment of a
// decision. A host without an entry gives an answer that says nothing.
type fakeChecks struct {
	mu    sync.Mutex
	found map[string]resource.HostObservation
	gate  chan struct{}
	// during, when set, runs while a check is under way.
	during func()
}

// hold makes checks wait until the returned release.
func (f *fakeChecks) hold() (release func()) {
	gate := make(chan struct{})
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gate = gate

	return func() { close(gate) }
}

func (f *fakeChecks) ReconcileHost(_ context.Context, host *resource.Host) (resource.HostObservation, error) {
	f.mu.Lock()
	gate, found, during := f.gate, f.found[host.Metadata.Name], f.during
	f.mu.Unlock()
	if during != nil {
		during()
	}
	if gate != nil {
		<-gate
	}

	return found, nil
}

// set says what a check of the named host finds now. keys are the fingerprints
// it presents.
func (f *fakeChecks) set(name, ready, reachableReason string, status resource.ConditionStatus, keys ...string) {
	observed := make([]resource.ObservedHostKey, 0, len(keys))
	for _, key := range keys {
		observed = append(observed, resource.ObservedHostKey{Algorithm: "ssh-ed25519", Fingerprint: key})
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.found[name] = resource.HostObservation{Conditions: []resource.Condition{
		{Type: "Ready", Status: resource.ConditionFalse, Reason: ready},
		{Type: "Reachable", Status: status, Reason: reachableReason},
	}, ObservedHostKeys: observed}
}

func (f *fakeChecks) silent(name string) {
	f.set(name, "ConnectionTimedOut", "ConnectionTimedOut", resource.ConditionFalse)
}

// useFakeChecks makes the servers built after it check hosts with the fake.
func useFakeChecks(t *testing.T) *fakeChecks {
	t.Helper()
	checks, previous := &fakeChecks{found: map[string]resource.HostObservation{}}, joinChecker
	joinChecker = func(service.HostChecker) service.HostChecker { return checks }
	t.Cleanup(func() { joinChecker = previous })

	return checks
}

// A join never removes a server that may still be there.
func TestJoinDoesNotReplaceALiveHost(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		p := useFakeChecks(t)
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(name string, keys ...string) joinAnswer {
			return s.join("203.0.113.50", "", map[string]any{"token": web.Token, "name": name, "hostKeys": keys})
		}
		a, _ := hostKey(t)
		b, bFingerprint := hostKey(t)
		_, otherFingerprint := hostKey(t)
		first := join("nat-a", a)
		if first.status != http.StatusCreated {
			t.Fatalf("join = %d %s", first.status, first.body)
		}
		refused := func(when string) {
			t.Helper()
			if got := join("nat-b", b); got.status != http.StatusConflict {
				t.Fatalf("%s: join = %d %s, want 409", when, got.status, got.body)
			}
			if got := s.hosts()["nat-a"]; got.Metadata.ID != first.HostID {
				t.Fatalf("%s: the first host is gone", when)
			}
		}
		refused("a check that says nothing")
		// What the last probe stored does not count, only what a check finds now.
		stored := storedProbes(t, s)
		stored("nat-a", silent)
		p.set("nat-a", "SSHVerified", "Reachable", resource.ConditionTrue)
		refused("answering, though the stored probe says silent")
		p.set("nat-a", "AuthenticationFailed", "AuthenticationFailed", resource.ConditionFalse)
		refused("refusing the login")
		p.set("nat-a", "HostKeyChanged", "Reachable", resource.ConditionTrue, otherFingerprint)
		refused("presenting somebody else's key")

		// The same server with a key more is the same host.
		if got := join("nat-a", a, b); got.status != http.StatusOK || got.HostID != first.HostID {
			t.Fatalf("an overlapping key set = %d %s, want 200", got.status, got.body)
		}

		// The address presents the joining server's key: the old one is gone.
		p.set("nat-a", "HostKeyChanged", "Reachable", resource.ConditionTrue, bFingerprint)
		if got := join("nat-b", b); got.status != http.StatusCreated {
			t.Fatalf("the joiner holds the address = %d %s", got.status, got.body)
		}
		if _, there := s.hosts()["nat-a"]; there {
			t.Fatal("the replaced host is still there")
		}
	})
}

// storedProbes writes a probe result as the Host controller does.
func storedProbes(t *testing.T, s joinSetup) func(name string, condition resource.Condition) {
	t.Helper()
	stores, err := openStores(context.Background(), *s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })

	return func(name string, condition resource.Condition) {
		t.Helper()
		id := resource.ID(s.hosts()[name].Metadata.ID)
		host, err := stores.ResourceHosts.GetHost(context.Background(), domain.DefaultWorkspaceID, id)
		if err != nil {
			t.Fatal(err)
		}
		observeHost(t, stores, resource.ObserveHostCommand{WorkspaceID: domain.DefaultWorkspaceID, ID: id,
			ExpectedGeneration: host.Metadata.Generation, Phase: resource.HostActive,
			Conditions: []resource.Condition{condition}, Now: time.Now().UTC()})
	}
}

// What an owner changed since the server joined is not thrown away.
func TestJoinDoesNotReplaceAHostThatWasChanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		p := useFakeChecks(t)
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		a, _ := hostKey(t)
		first := s.join("203.0.113.60", "", map[string]any{"token": web.Token, "name": "kept", "hostKeys": []string{a}})
		host := s.hosts()["kept"]
		s.c.mustJSON(http.MethodPatch, "/api/v1/managed/hosts/"+first.HostID+"/labels", s.owner,
			map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"tier": "web", "keep": "me"}}, http.StatusOK, nil)
		p.silent("kept")
		b, _ := hostKey(t)
		if got := s.join("203.0.113.60", "", map[string]any{"token": web.Token, "name": "new", "hostKeys": []string{b}}); got.status != http.StatusForbidden ||
			!strings.Contains(got.body, "an owner") {
			t.Fatalf("join = %d %s, want 403: trying again changes nothing", got.status, got.body)
		}
		if _, there := s.hosts()["kept"]; !there {
			t.Fatal("the changed host is gone")
		}
	})
}

// What an owner declared about the host would go with it: such a host stays.
func TestJoinDoesNotReplaceAHostWithRelationships(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		p := useFakeChecks(t)
		s, db := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(address, name, key string) joinAnswer {
			return s.join(address, "", map[string]any{"token": web.Token, "name": name, "hostKeys": []string{key}})
		}
		old, _ := hostKey(t)
		other, _ := hostKey(t)
		first := join("203.0.113.61", "old", old)
		second := join("203.0.113.62", "other", other)
		if first.status != http.StatusCreated || second.status != http.StatusCreated {
			t.Fatalf("join = %d %s, %d %s", first.status, first.body, second.status, second.body)
		}
		next, _ := hostKey(t)
		again := func() joinAnswer { return join("203.0.113.61", "next", next) }
		p.silent("old")
		// Either end of a relationship keeps the host.
		for _, ends := range [][2]string{{first.HostID, second.HostID}, {second.HostID, first.HostID}} {
			var made struct {
				ID string `json:"id"`
			}
			s.c.mustJSON(http.MethodPost, "/api/v1/managed/host-relationships", s.owner, map[string]any{
				"from": map[string]any{"host": ends[0]}, "to": map[string]any{"host": ends[1]}}, http.StatusCreated, &made)
			if got := s.joinUntilGone(db, again); got.status != http.StatusForbidden {
				t.Fatalf("a host with a relationship: %d %s, want 403", got.status, got.body)
			}
			if got := s.hosts()["old"]; got.Metadata.ID != first.HostID {
				t.Fatal("the host with a relationship is gone")
			}
			s.c.mustJSON(http.MethodDelete, "/api/v1/managed/host-relationships/"+made.ID, s.owner, nil, http.StatusNoContent, nil)
		}
		if got := s.joinUntilGone(db, again); got.status != http.StatusCreated {
			t.Fatalf("without relationships = %d %s, want 201", got.status, got.body)
		}
	})
}

// A server that comes again with a key that Machinarchy does not trust is told
// so: the script would else say that all is well while the check of the host
// says that its key changed.
func TestJoinAgainSaysWhichKeysAreNotTrusted(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(keys ...string) joinAnswer {
			return s.join("203.0.113.63", "", map[string]any{"token": web.Token, "name": "n", "hostKeys": keys})
		}
		kept, keptFingerprint := hostKey(t)
		fresh, freshFingerprint := hostKey(t)
		if got := join(kept); got.status != http.StatusCreated || got.Note != "" || got.Untrusted != nil {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		if got := join(kept); got.status != http.StatusOK || got.Note != "" || got.Untrusted != nil {
			t.Errorf("the same keys again = %d %s", got.status, got.body)
		}
		got := join(kept, fresh)
		if got.status != http.StatusOK || !slices.Equal(got.Untrusted, []string{freshFingerprint}) ||
			!strings.Contains(got.Note, "machinarchy hosts trust n") {
			t.Errorf("a key more = %d %s", got.status, got.body)
		}
		if trust := s.hosts()["n"].Spec.AccessTarget.Trust; !slices.Equal(trust, []string{keptFingerprint}) {
			t.Errorf("trusted keys = %v: a join adds none", trust)
		}
	})
}

// A join token whose access entry cannot be joined any more says that waiting
// does not help.
func TestJoinWithAnUnusableEntryIsNotForTryingAgain(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, db := joinServer(t, engine)
		web := s.token("web", nil)
		if _, err := db.Exec(`UPDATE join_tokens SET access_profile_id = 'gone'`); err != nil {
			t.Fatal(err)
		}
		key, _ := hostKey(t)
		got := s.join("203.0.113.64", "", map[string]any{"token": web.Token, "name": "n", "hostKeys": []string{key}})
		if got.status != http.StatusForbidden || !strings.Contains(got.body, "access entry") {
			t.Errorf("join = %d %s, want 403", got.status, got.body)
		}
	})
}

// Another join, an owner or the sweeper can remove the old host while it is
// being checked: the answer is to try again, and the next try gets in.
func TestJoinWhenTheHostItWouldReplaceGoesMeanwhile(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		checks := useFakeChecks(t)
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		join := func(name, key string) joinAnswer {
			return s.join("203.0.113.65", "", map[string]any{"token": web.Token, "name": name, "hostKeys": []string{key}})
		}
		old, _ := hostKey(t)
		if got := join("old", old); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		host := s.hosts()["old"]
		checks.silent("old")
		checks.during = func() {
			s.c.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v1/managed/hosts/%s?revision=%d", host.Metadata.ID, host.Metadata.Revision),
				s.owner, nil, http.StatusNoContent, nil)
		}
		next, _ := hostKey(t)
		if got := join("next", next); got.status != http.StatusConflict {
			t.Fatalf("join while the old host goes = %d %s, want 409", got.status, got.body)
		}
		checks.during = nil
		if got := join("next", next); got.status != http.StatusCreated {
			t.Errorf("the next try = %d %s, want 201", got.status, got.body)
		}
	})
}
