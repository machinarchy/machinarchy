package bootstrap

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/store"
)

// probes writes probe results as the Host controller does.
type probes struct {
	joinSetup
	stores *store.Stores
}

func newProbes(t *testing.T, s joinSetup) probes {
	t.Helper()
	stores, err := openStores(context.Background(), *s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	return probes{joinSetup: s, stores: stores}
}

// probed stores what a probe of the named host found just now. keys are the
// fingerprints it presented.
func (p probes) probed(name, ready, reachableReason string, status resource.ConditionStatus, keys ...string) {
	t := p.c.t
	t.Helper()
	id := resource.ID(p.hosts()[name].Metadata.ID)
	host, err := p.stores.ResourceHosts.GetHost(context.Background(), domain.DefaultWorkspaceID, id)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	observed := make([]resource.ObservedHostKey, 0, len(keys))
	for _, key := range keys {
		observed = append(observed, resource.ObservedHostKey{Algorithm: "ssh-ed25519", Fingerprint: key, FirstSeenAt: now, LastSeenAt: now})
	}
	if err := p.stores.ResourceHosts.ObserveHost(context.Background(), resource.ObserveHostCommand{
		WorkspaceID: domain.DefaultWorkspaceID, ID: id, ExpectedGeneration: host.Metadata.Generation, Phase: resource.HostActive,
		Conditions: []resource.Condition{
			{Type: "Ready", Status: resource.ConditionFalse, Reason: ready},
			{Type: "Reachable", Status: status, Reason: reachableReason},
		}, Keys: observed, Now: now,
	}); err != nil {
		t.Fatal(err)
	}
}

func (p probes) silent(name string) {
	p.probed(name, "ConnectionTimedOut", "ConnectionTimedOut", resource.ConditionFalse)
}

// A join never removes a server that may still be there.
func TestJoinDoesNotReplaceALiveHost(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		p := newProbes(t, s)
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
		refused("never probed")
		p.probed("nat-a", "SSHVerified", "Reachable", resource.ConditionTrue)
		refused("answering")
		p.probed("nat-a", "AuthenticationFailed", "AuthenticationFailed", resource.ConditionFalse)
		refused("refusing the login")
		p.probed("nat-a", "HostKeyChanged", "Reachable", resource.ConditionTrue, otherFingerprint)
		refused("presenting somebody else's key")

		// The same server with a key more is the same host.
		if got := join("nat-a", a, b); got.status != http.StatusOK || got.HostID != first.HostID {
			t.Fatalf("an overlapping key set = %d %s, want 200", got.status, got.body)
		}

		// The address presents the joining server's key: the old one is gone.
		p.probed("nat-a", "HostKeyChanged", "Reachable", resource.ConditionTrue, bFingerprint)
		if got := join("nat-b", b); got.status != http.StatusCreated {
			t.Fatalf("the joiner holds the address = %d %s", got.status, got.body)
		}
		if _, there := s.hosts()["nat-a"]; there {
			t.Fatal("the replaced host is still there")
		}
	})
}

// What an owner changed since the server joined is not thrown away.
func TestJoinDoesNotReplaceAHostThatWasChanged(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		p := newProbes(t, s)
		web := s.token("web", nil)
		a, _ := hostKey(t)
		first := s.join("203.0.113.60", "", map[string]any{"token": web.Token, "name": "kept", "hostKeys": []string{a}})
		host := s.hosts()["kept"]
		s.c.mustJSON(http.MethodPatch, "/api/v1/managed/hosts/"+first.HostID+"/labels", s.owner,
			map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"tier": "web", "keep": "me"}}, http.StatusOK, nil)
		p.silent("kept")
		b, _ := hostKey(t)
		if got := s.join("203.0.113.60", "", map[string]any{"token": web.Token, "name": "new", "hostKeys": []string{b}}); got.status != http.StatusConflict {
			t.Fatalf("join = %d %s, want 409", got.status, got.body)
		}
		if _, there := s.hosts()["kept"]; !there {
			t.Fatal("the changed host is gone")
		}
	})
}
