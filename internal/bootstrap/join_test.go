package bootstrap

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// hostKey is a new public SSH host key: its line and its fingerprint.
func hostKey(t *testing.T) (string, string) {
	t.Helper()
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key))) + " root@server", ssh.FingerprintSHA256(key)
}

type joinAnswer struct {
	status int
	body   string
	retry  string
	HostID string `json:"hostId"`
	Name   string `json:"name"`
	// Set when the server is there already with other keys.
	Untrusted []string `json:"untrustedHostKeys"`
	Note      string   `json:"note"`
}

// join calls the route that needs no sign-in, as a server at address does.
// forwarded, when not empty, is the X-Forwarded-For header of a proxy.
func (s joinSetup) join(address, forwarded string, body map[string]any) joinAnswer {
	s.c.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		s.c.t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/join", bytes.NewReader(data))
	request.RemoteAddr = address + ":40000"
	request.Header.Set("Content-Type", "application/json")
	if forwarded != "" {
		request.Header.Set("X-Forwarded-For", forwarded)
	}
	recorder := httptest.NewRecorder()
	s.c.handler.ServeHTTP(recorder, request)
	answer := joinAnswer{status: recorder.Code, body: recorder.Body.String(), retry: recorder.Header().Get("Retry-After")}
	_ = json.Unmarshal(recorder.Body.Bytes(), &answer)
	return answer
}

func (s joinSetup) token(name string, change map[string]any) joinTokenAnswer {
	s.c.t.Helper()
	body := map[string]any{"name": name, "accessProfileId": s.profile, "maxHosts": 20, "labels": map[string]string{"tier": name}}
	for key, value := range change {
		body[key] = value
	}
	var made joinTokenAnswer
	s.c.mustJSON(http.MethodPost, "/api/v1/agents/join-tokens", s.owner, body, http.StatusCreated, &made)
	return made
}

type joinedHost struct {
	Metadata struct {
		ID            string            `json:"id"`
		Name          string            `json:"name"`
		EnvironmentID int               `json:"environmentId"`
		Labels        map[string]string `json:"labels"`
		Revision      uint64            `json:"revision"`
	} `json:"metadata"`
	Spec struct {
		AccessProfileID string `json:"accessProfileId"`
		AccessTarget    struct {
			Endpoint string   `json:"endpoint"`
			Trust    []string `json:"trust"`
		} `json:"accessTarget"`
	} `json:"spec"`
}

// hosts returns the hosts by name.
func (s joinSetup) hosts() map[string]joinedHost {
	s.c.t.Helper()
	var list struct {
		Items []joinedHost `json:"items"`
	}
	s.c.mustJSON(http.MethodGet, "/api/v1/managed/hosts?limit=500", s.owner, nil, http.StatusOK, &list)
	byName := map[string]joinedHost{}
	for _, host := range list.Items {
		byName[host.Metadata.Name] = host
	}
	return byName
}

func (s joinSetup) tokenState(id string) (hosts, refused int) {
	s.c.t.Helper()
	var list struct {
		Items []struct {
			ID      string `json:"id"`
			Hosts   int    `json:"hosts"`
			Refused int    `json:"refused"`
		} `json:"items"`
	}
	s.c.mustJSON(http.MethodGet, "/api/v1/agents/join-tokens", s.owner, nil, http.StatusOK, &list)
	for _, item := range list.Items {
		if item.ID == id {
			return item.Hosts, item.Refused
		}
	}
	s.c.t.Fatalf("token %s is not listed", id)
	return 0, 0
}

// joinServer is a joinSetup behind the trusted proxy 10.0.0.2, and its database.
func joinServer(t *testing.T, engine bootconfig.DatabaseEngine) (joinSetup, *sql.DB) {
	t.Helper()
	const password = "join-owner-secret-phrase"
	var database bootconfig.DatabaseConfig
	full := new(bootconfig.Config)
	c := newEngineServer(t, engine, "join", password, func(cfg *bootconfig.Config) {
		cfg.HTTP.TrustedProxies = []netip.Prefix{netip.MustParsePrefix("10.0.0.0/24")}
		cfg.SSHTargetPolicy.AllowedPorts = []uint16{22}
		cfg.Execution.Enabled, cfg.Execution.AllowAny = true, true
		database = cfg.Database
		*full = *cfg
	})
	owner := ownerLogin(c, password)
	driver, source := "sqlite", database.Path
	if engine == bootconfig.Postgres {
		driver, source = "pgx", database.URL
	}
	db, err := sql.Open(driver, source)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return joinSetup{c: c, owner: owner, profile: generatedProfile(c, owner, "deploy"), cfg: full}, db
}

func TestJoin(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		checks := useFakeChecks(t)
		s, db := joinServer(t, engine)
		web := s.token("web", nil)
		key, fingerprint := hostKey(t)
		request := func(token, name string, keys ...string) map[string]any {
			return map[string]any{"token": token, "name": name, "hostKeys": keys}
		}

		// A new server becomes a host of the token's environment, tags and
		// entry, at the address it calls from, with the keys it sent.
		first := s.join("203.0.113.10", "", request(web.Token, "Web-01.", key))
		if first.status != http.StatusCreated || first.HostID == "" || first.Name != "web-01" {
			t.Fatalf("join = %d %s", first.status, first.body)
		}
		host := s.hosts()["web-01"]
		if host.Metadata.ID != first.HostID || host.Metadata.EnvironmentID != web.EnvironmentID || host.Metadata.Labels["tier"] != "web" ||
			host.Spec.AccessProfileID != s.profile || host.Spec.AccessTarget.Endpoint != "203.0.113.10:22" ||
			!slices.Equal(host.Spec.AccessTarget.Trust, []string{fingerprint}) {
			t.Fatalf("host = %+v", host)
		}

		// The machine chooses neither its tags nor its address.
		for _, extra := range []string{"labels", "environmentId", "address", "accessProfileId"} {
			body := request(web.Token, "other", key)
			body[extra] = "x"
			if got := s.join("203.0.113.11", "", body); got.status != http.StatusBadRequest {
				t.Errorf("a join that names %s = %d %s, want 400", extra, got.status, got.body)
			}
		}

		// The same server again: nothing is added.
		if again := s.join("203.0.113.10", "", request(web.Token, "web-01", key)); again.status != http.StatusOK || again.HostID != first.HostID {
			t.Errorf("the same server again = %d %s", again.status, again.body)
		}

		// Behind a trusted proxy the address is the client's; from anyone
		// else the header counts for nothing.
		proxied, _ := hostKey(t)
		if got := s.join("10.0.0.2", "203.0.113.12", request(web.Token, "proxied", proxied)); got.status != http.StatusCreated {
			t.Fatalf("join through the proxy = %d %s", got.status, got.body)
		}
		if hosts := s.hosts(); hosts["proxied"].Spec.AccessTarget.Endpoint != "203.0.113.12:22" {
			t.Errorf("address = %q", hosts["proxied"].Spec.AccessTarget.Endpoint)
		}
		// A header that could let the caller choose its address is refused,
		// and the answer names the setting.
		for name, from := range map[string][2]string{
			"a header of its own":             {"203.0.113.13", "198.51.100.99"},
			"a caller inside a trusted range": {"10.0.0.5", "10.0.0.9"},
			"every entry is trusted":          {"10.0.0.2", "10.0.0.7, 10.0.0.5"},
			// The proxy adds its caller after what the caller sent.
			"a caller's own entry before the proxy's": {"10.0.0.2", "198.51.100.99, 10.0.0.5"},
			"two entries": {"10.0.0.2", "198.51.100.99, 203.0.113.14"},
		} {
			forged, _ := hostKey(t)
			got := s.join(from[0], from[1], request(web.Token, "forged", forged))
			if got.status != http.StatusBadRequest || !strings.Contains(got.body, "MACHINARCHY_TRUSTED_PROXIES") {
				t.Errorf("%s = %d %s, want 400", name, got.status, got.body)
			}
		}
		if _, there := s.hosts()["forged"]; there {
			t.Error("a refused join made a host")
		}
		six, _ := hostKey(t)
		if got := s.join("[2001:db8::7]", "", request(web.Token, "six", six)); got.status != http.StatusCreated ||
			s.hosts()["six"].Spec.AccessTarget.Endpoint != "[2001:db8::7]:22" {
			t.Errorf("IPv6 join = %d %s, %q", got.status, got.body, s.hosts()["six"].Spec.AccessTarget.Endpoint)
		}

		// A taken name gets an ending; the host that has it is not touched.
		third, _ := hostKey(t)
		taken := s.join("203.0.113.14", "", request(web.Token, "web-01", third))
		if taken.status != http.StatusCreated || !strings.HasPrefix(taken.Name, "web-01-") || len(taken.Name) != len("web-01-")+4 || taken.HostID == first.HostID {
			t.Errorf("a taken name = %d %s", taken.status, taken.body)
		}

		// The same address with other keys: a new server takes the place of
		// one that no longer answers.
		checks.silent("web-01")
		renewed, renewedFingerprint := hostKey(t)
		replaced := s.joinUntilGone(db, func() joinAnswer {
			return s.join("203.0.113.10", "", request(web.Token, "web-01", renewed))
		})
		if replaced.status != http.StatusCreated || replaced.HostID == first.HostID || replaced.Name != "web-01" {
			t.Fatalf("a new server at the address = %d %s", replaced.status, replaced.body)
		}
		if got := s.hosts()["web-01"]; got.Metadata.ID != replaced.HostID || !slices.Equal(got.Spec.AccessTarget.Trust, []string{renewedFingerprint}) {
			t.Errorf("after the replacement web-01 = %+v", got)
		}

		// Any other host at the address: refused.
		var manual joinedHost
		s.c.mustJSON(http.MethodPost, "/api/v1/managed/hosts", s.owner, map[string]any{"name": "by-hand",
			"spec": map[string]any{"accessTarget": map[string]any{"endpoint": "203.0.113.20"}}}, http.StatusCreated, &manual)
		if got := s.join("203.0.113.20", "", request(web.Token, "intruder", key)); got.status != http.StatusForbidden || !strings.Contains(got.body, "an owner") || strings.Contains(got.body, "revision") {
			t.Errorf("the address of another host = %d %s, want 403", got.status, got.body)
		}
		other := s.token("other-group", nil)
		if got := s.join("203.0.113.14", "", request(other.Token, "intruder", third)); got.status != http.StatusForbidden {
			t.Errorf("the address of a host of another token = %d %s, want 403", got.status, got.body)
		}
		if _, refused := s.tokenState(other.ID); refused != 1 {
			t.Errorf("the other token counts %d refusals, want 1", refused)
		}

		// The SSH network rules stay.
		if got := s.join("192.168.7.7", "", request(web.Token, "inside", key)); got.status != http.StatusBadRequest ||
			!strings.Contains(got.body, "not permitted") {
			t.Errorf("an address outside the rules = %d %s", got.status, got.body)
		}
		for name, body := range map[string]map[string]any{
			"no key":     request(web.Token, "x"),
			"no name":    request(web.Token, "", key),
			"a bad name": request(web.Token, "a b;c", key),
			"a bad key":  request(web.Token, "x", "ssh-ed25519 nonsense"),
			"nine keys":  request(web.Token, "x", key, key, key, key, key, key, key, key, key),
			"no token":   request("", "x", key),
		} {
			if got := s.join("203.0.113.30", "", body); got.status != http.StatusBadRequest {
				t.Errorf("%s = %d %s, want 400", name, got.status, got.body)
			}
		}

		status, events := s.c.call(http.MethodGet, "/api/v1/audit/events?limit=500", s.owner, nil)
		for _, want := range []string{"resource_host.joined", `"address":"203.0.113.10"`, fingerprint, "sent by the server with a join token"} {
			if status != http.StatusOK || !strings.Contains(string(events), want) {
				t.Errorf("the audit trail lacks %q", want)
			}
		}
		if strings.Contains(string(events), web.Token) {
			t.Error("the audit trail holds the token")
		}
	})
}

// A token that is unknown, full, over or revoked gets the same answer, and
// wrong tokens are slowed down.
func TestJoinRefusals(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, db := joinServer(t, engine)
		join := func(address, token string) joinAnswer {
			key, _ := hostKey(t)
			return s.join(address, "", map[string]any{"token": token, "name": "n", "hostKeys": []string{key}})
		}
		full := s.token("full", map[string]any{"maxHosts": 1})
		in := join("203.0.113.1", full.Token)
		if in.status != http.StatusCreated {
			t.Fatalf("join = %d %s", in.status, in.body)
		}
		revoked := s.token("revoked", nil)
		s.c.mustJSON(http.MethodDelete, "/api/v1/agents/join-tokens/"+revoked.ID, s.owner, nil, http.StatusNoContent, nil)
		over := s.token("over", nil)
		if _, err := db.Exec(fmt.Sprintf(`UPDATE join_tokens SET expires_at = '%s' WHERE id = '%s'`,
			time.Now().Add(-time.Minute).UTC().Format("2006-01-02T15:04:05.000000000Z07:00"), over.ID)); err != nil {
			t.Fatal(err)
		}

		unknown := join("203.0.113.2", "maj_unknown")
		if unknown.status != http.StatusUnauthorized {
			t.Fatalf("an unknown token = %d %s, want 401", unknown.status, unknown.body)
		}
		for i, token := range []string{full.Token, revoked.Token, over.Token} {
			got := join(fmt.Sprintf("203.0.113.%d", 3+i), token)
			if got.status != unknown.status || got.body != unknown.body {
				t.Errorf("refusal %d = %d %s, want the answer for an unknown token: %d %s", i, got.status, got.body, unknown.status, unknown.body)
			}
		}
		for name, id := range map[string]string{"full": full.ID, "revoked": revoked.ID, "over": over.ID} {
			if _, refused := s.tokenState(id); refused != 1 {
				t.Errorf("the %s token counts %d refusals, want 1", name, refused)
			}
		}
		if len(s.hosts()) != 1 {
			t.Fatalf("hosts = %v", s.hosts())
		}

		// The limit counts hosts that exist, so removing one makes room.
		s.c.mustJSON(http.MethodDelete, fmt.Sprintf("/api/v1/managed/hosts/%s?revision=%d", in.HostID, s.hosts()["n"].Metadata.Revision),
			s.owner, nil, http.StatusNoContent, nil)
		if hosts, _ := s.tokenState(full.ID); hosts != 0 {
			t.Errorf("hosts of the token after the removal = %d", hosts)
		}
		if got := join("203.0.113.9", full.Token); got.status != http.StatusCreated {
			t.Errorf("join after a removal = %d %s", got.status, got.body)
		}

		var slowed joinAnswer
		for range 12 {
			if slowed = join("203.0.113.66", "maj_guess"); slowed.status == http.StatusTooManyRequests {
				break
			}
		}
		if slowed.status != http.StatusTooManyRequests || slowed.retry == "" {
			t.Fatalf("after many wrong tokens = %d %s, Retry-After %q", slowed.status, slowed.body, slowed.retry)
		}
		good := s.token("good", nil)
		if got := join("203.0.113.67", good.Token); got.status != http.StatusCreated {
			t.Errorf("another address is slowed too: %d %s", got.status, got.body)
		}
	})
}

// The host, its trusted keys, its place in the token and the audit events come
// in one transaction.
func TestJoinIsOneTransaction(t *testing.T) {
	s, db := joinServer(t, bootconfig.SQLite)
	web := s.token("web", nil)
	key, _ := hostKey(t)
	request := map[string]any{"token": web.Token, "name": "n", "hostKeys": []string{key}}
	if _, err := db.Exec(`CREATE TRIGGER no_join BEFORE INSERT ON join_hosts BEGIN SELECT RAISE(ABORT, 'broken'); END`); err != nil {
		t.Fatal(err)
	}
	if got := s.join("203.0.113.1", "", request); got.status != http.StatusInternalServerError {
		t.Fatalf("join on a broken database = %d %s", got.status, got.body)
	}
	_, events := s.c.call(http.MethodGet, "/api/v1/audit/events?limit=500", s.owner, nil)
	if len(s.hosts()) != 0 || strings.Contains(string(events), "resource_host.joined") || strings.Contains(string(events), "resource_host.created") {
		t.Errorf("something of the failed join is left: %v", s.hosts())
	}
}

// Servers that start together stay within the limit, and each gets a name of
// its own.
func TestJoinAtOnce(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		web := s.token("web", map[string]any{"maxHosts": 5})
		keys := make([]string, 12)
		for i := range keys {
			keys[i], _ = hostKey(t)
		}
		answers := make([]joinAnswer, len(keys))
		var group sync.WaitGroup
		for i := range keys {
			group.Go(func() {
				answers[i] = s.join(fmt.Sprintf("203.0.113.%d", i+1), "", map[string]any{"token": web.Token, "name": "web", "hostKeys": []string{keys[i]}})
			})
		}
		group.Wait()
		statuses := map[int]int{}
		for _, answer := range answers {
			statuses[answer.status]++
		}
		if statuses[http.StatusCreated] != 5 || statuses[http.StatusUnauthorized] != 7 {
			t.Errorf("answers = %v", statuses)
		}
		if hosts, _ := s.tokenState(web.ID); hosts != 5 || len(s.hosts()) != 5 {
			t.Errorf("hosts = %d of the token, %d in all", hosts, len(s.hosts()))
		}
	})
}

// Making a token says what its servers will get, with the limits, and the list
// says what needs a look.
func TestJoinTokenSaysWhatServersWillGet(t *testing.T) {
	forEachEngine(t, func(t *testing.T, engine bootconfig.DatabaseEngine) {
		s, _ := joinServer(t, engine)
		c, owner := s.c, s.owner
		var configuration, group struct {
			ID string `json:"id"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/managed/configurations", owner, map[string]any{"name": "motd",
			"document": "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec: {path: /etc/motd, content: x}\n"},
			http.StatusCreated, &configuration)
		c.mustJSON(http.MethodPost, "/api/v1/managed/groups", owner, map[string]any{"name": "web-tier", "selector": "tier=web"}, http.StatusCreated, &group)
		for name, rule := range map[string]map[string]any{
			"web":    {"selector": "environment=default,tier=web"},
			"others": {"selector": "environment=default,tier=db"},
		} {
			c.mustJSON(http.MethodPost, "/api/v1/managed/config-assignments", owner, map[string]any{"name": name, "configurationId": configuration.ID,
				"revision": 1, "targets": rule, "maxTargets": 5, "waitForHosts": true}, http.StatusCreated, nil)
		}
		key, _ := hostKey(t)
		first := s.token("first", map[string]any{"labels": map[string]string{"tier": "web"}, "maxHosts": 1})
		if got := s.join("203.0.113.1", "", map[string]any{"token": first.Token, "name": "a", "hostKeys": []string{key}}); got.status != http.StatusCreated {
			t.Fatalf("join = %d %s", got.status, got.body)
		}
		c.mustJSON(http.MethodPost, "/api/v1/managed/schedules", owner, map[string]any{"name": "nightly",
			"timetable": map[string]any{"cron": "0 3 * * *", "timeZone": "UTC"},
			"task":      map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}, "concurrency": 1,
			"targets": map[string]any{"groups": []string{"web-tier"}}, "maxTargets": 3}, http.StatusCreated, nil)

		var made struct {
			Reaches []struct {
				Kind     string `json:"kind"`
				Name     string `json:"name"`
				Hosts    int    `json:"hosts"`
				MaxHosts int    `json:"maxTargets"`
			} `json:"reaches"`
		}
		c.mustJSON(http.MethodPost, "/api/v1/agents/join-tokens", owner, map[string]any{"name": "web", "accessProfileId": s.profile,
			"maxHosts": 20, "labels": map[string]string{"tier": "web"}}, http.StatusCreated, &made)
		var got []string
		for _, reach := range made.Reaches {
			got = append(got, fmt.Sprintf("%s %s %d/%d", reach.Kind, reach.Name, reach.Hosts, reach.MaxHosts))
		}
		if !slices.Equal(got, []string{"assignment web 1/5", "schedule nightly 1/3"}) {
			t.Errorf("reaches = %v", got)
		}

		var list struct {
			Items []struct {
				Name     string   `json:"name"`
				Warnings []string `json:"warnings"`
			} `json:"items"`
		}
		c.mustJSON(http.MethodGet, "/api/v1/agents/join-tokens", owner, nil, http.StatusOK, &list)
		for _, item := range list.Items {
			// A token made just now is not ending, also the one of a day.
			var want []string
			if item.Name == "first" {
				want = []string{"full"}
			}
			if !slices.Equal(item.Warnings, want) {
				t.Errorf("%s: warnings = %v, want %v", item.Name, item.Warnings, want)
			}
		}
	})
}
