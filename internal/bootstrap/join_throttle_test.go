package bootstrap

import (
	"net/http"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// guessUntilSlowed sends wrong tokens from address until it has to wait.
func (s joinSetup) guessUntilSlowed(address string) joinAnswer {
	s.c.t.Helper()
	key, _ := hostKey(s.c.t)
	for range 12 {
		got := s.join(address, "", map[string]any{"token": "maj_guess", "name": "n", "hostKeys": []string{key}})
		if got.status == http.StatusTooManyRequests {
			return got
		}
	}
	s.c.t.Fatal("wrong tokens are not slowed down")
	return joinAnswer{}
}

// Wrong tokens from an address that several machines share hold back nobody
// who has a good one (security review F7). Whoever holds a token that does not
// let the server in waits like whoever guesses, so the two look the same.
func TestJoinWaitsOnlyForUnknownTokens(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		full := s.token("full", map[string]any{"maxHosts": 1})
		revoked := s.token("revoked", nil)
		s.c.mustJSON(http.MethodDelete, "/api/v1/agents/join-tokens/"+revoked.ID, s.owner, nil, http.StatusNoContent, nil)
		join := func(address, token string) joinAnswer {
			key, _ := hostKey(t)
			return s.join(address, "", map[string]any{"token": token, "name": "n", "hostKeys": []string{key}})
		}
		if got := join("203.0.113.1", full.Token); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}

		// A token that refuses counts against itself, not against the address.
		for range 12 {
			if got := join("203.0.113.70", revoked.Token); got.status != http.StatusUnauthorized {
				t.Fatalf("a revoked token = %d %s, want 401", got.status, got.body)
			}
		}
		if got := join("203.0.113.70", "maj_unknown"); got.status != http.StatusUnauthorized {
			t.Errorf("an unknown token after a revoked one = %d %s, want 401", got.status, got.body)
		}

		slowed := s.guessUntilSlowed("203.0.113.66")
		for name, token := range map[string]string{"full": full.Token, "revoked": revoked.Token} {
			if got := join("203.0.113.66", token); got.status != slowed.status || got.body != slowed.body {
				t.Errorf("a %s token while the address waits = %d %s, want %d %s", name, got.status, got.body, slowed.status, slowed.body)
			}
		}
		if got := join("203.0.113.66", web.Token); got.status != http.StatusCreated {
			t.Errorf("a good token behind the same address = %d %s, want 201", got.status, got.body)
		}
	})
}

// A full token gets the answer of an unknown one whatever stands at the
// address (security review F8), except where the join adds no host.
func TestJoinFullTokenSaysNothingAboutTheAddress(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		useFakeChecks(t)
		s, _ := joinServer(t, engine)
		full := s.token("full", map[string]any{"maxHosts": 2})
		other := s.token("other", nil)
		join := func(address, token string, keys ...string) joinAnswer {
			return s.join(address, "", map[string]any{"token": token, "name": "n", "hostKeys": keys})
		}
		kept, _ := hostKey(t)
		edited, _ := hostKey(t)
		theirs, _ := hostKey(t)
		for address, key := range map[string]string{"203.0.113.1": kept, "203.0.113.2": edited} {
			if got := join(address, full.Token, key); got.status != http.StatusCreated {
				t.Fatalf("join = %d %s", got.status, got.body)
			}
		}
		if got := join("203.0.113.3", other.Token, theirs); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		s.c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", s.owner, map[string]any{"name": "by-hand",
			"spec": map[string]any{"accessTarget": map[string]any{"endpoint": "203.0.113.4"}}}, http.StatusCreated, nil)
		for name, host := range s.hosts() {
			if host.Spec.AccessTarget.Endpoint == "203.0.113.2:22" {
				s.c.mustJSON(http.MethodPatch, "/api/v1/managed/hosts/"+host.Metadata.ID+"/labels", s.owner,
					map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"keep": name}}, http.StatusOK, nil)
			}
		}

		fresh, _ := hostKey(t)
		unknown := join("203.0.113.9", "maj_unknown", fresh)
		for name, address := range map[string]string{
			"a new address":                  "203.0.113.10",
			"the host of another token":      "203.0.113.3",
			"a host added by hand":           "203.0.113.4",
			"a host of its own, but edited":  "203.0.113.2",
			"an address the rules leave out": "192.168.7.7",
		} {
			if got := join(address, full.Token, fresh); got.status != unknown.status || got.body != unknown.body {
				t.Errorf("%s = %d %s, want %d %s", name, got.status, got.body, unknown.status, unknown.body)
			}
		}
		// Its own host: the same server is still there, and a rebuilt one
		// waits for the old one to go, not for room under the limit.
		if got := join("203.0.113.1", full.Token, kept); got.status != http.StatusOK {
			t.Errorf("the same server again = %d %s, want 200", got.status, got.body)
		}
		if got := join("203.0.113.1", full.Token, fresh); got.status != http.StatusConflict {
			t.Errorf("a rebuilt server while the old one stands = %d %s, want 409", got.status, got.body)
		}
	})
}

// Attempts sent at once stay bounded, also with a good token.
func TestJoinAttemptsAtOnceAreBounded(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		checks := useFakeChecks(t)
		s, _ := joinServer(t, engine)
		web := s.token("web", nil)
		first, _ := hostKey(t)
		request := func(key string) map[string]any {
			return map[string]any{"token": web.Token, "name": "n", "hostKeys": []string{key}}
		}
		if got := s.join("203.0.113.1", "", request(first)); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		release := checks.hold()
		answers := make(chan int, 12)
		for range 12 {
			key, _ := hostKey(t)
			go func() { answers <- s.join("203.0.113.1", "", request(key)).status }()
		}
		// What is over the bound is turned away while the others are checked.
		refused := 0
		for refused < 7 {
			select {
			case status := <-answers:
				if status != http.StatusTooManyRequests {
					t.Errorf("an answer before the checks end = %d, want 429", status)
				}
				refused++
			case <-time.After(10 * time.Second):
				t.Errorf("%d of 12 attempts at once were turned away, want 7", refused)
				refused = 99
			}
		}
		release()
		for range 5 {
			select {
			case <-answers:
			case <-time.After(10 * time.Second):
				t.Fatal("a join did not end")
			}
		}
	})
}
