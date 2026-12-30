package commands_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func hostJSON(id, name string, env int, profile, phase, ready, reason string, labels string) string {
	conditions := "[]"
	if ready != "" {
		conditions = fmt.Sprintf(`[{"type":"Ready","status":%q,"reason":%q}]`, ready, reason)
	}
	return fmt.Sprintf(`{"metadata":{"id":%q,"name":%q,"environmentId":%d,"revision":4,"labels":%s},`+
		`"spec":{"accessProfileId":%q,"accessTarget":{"endpoint":"%s.example:22","trust":["SHA256:trusted"]}},`+
		`"status":{"lastObservedAt":"2026-12-04T10:00:00Z","phase":%q,"conditions":%s,"observedHostKeys":[{"algorithm":"ssh-ed25519","fingerprint":"SHA256:trusted"},{"algorithm":"ssh-rsa","fingerprint":"SHA256:other"}]}}`,
		id, name, env, labels, profile, name, phase, conditions)
}

func hostsGroupServer(t *testing.T) *apiServer {
	t.Helper()
	hosts := strings.Join([]string{
		hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{"tier":"web"}`),
		hostJSON("h2", "web-02", 1, "prof-2", "Active", "False", "HostKeyPendingApproval", `{}`),
		hostJSON("h3", "db-01", 2, "prof-1", "Active", "False", "ConnectionFailed", `{}`),
		hostJSON("h4", "odd-01", 2, "prof-1", "Active", "False", "Weird", `{}`),
		hostJSON("h5", "chg-01", 2, "prof-1", "Active", "False", "HostKeyChanged", `{}`),
		hostJSON("h6", "new-01", 2, "prof-1", "Pending", "", "", `{}`),
		hostJSON("h7", "lab-01", 2, "prof-2", "Active", "False", "TargetNotAllowed", `{}`),
	}, ",")
	routes := map[string]string{
		"GET /api/v1/managed/groups":       `{"items":[` + groupJSON("g2", "web", "tier=web", "[]") + "," + groupJSON("g1", "front", "", `["g2"]`) + `]}`,
		"GET /api/v1/managed/groups/front": groupJSON("g1", "front", "", `["g2"]`),
		"GET /api/v1/environments":         `[{"id":1,"name":"production","description":""},{"id":2,"name":"staging","description":""}]`,
		"POST /api/v1/environments":        `{"id":3,"name":"x","description":""}`,
		"GET /api/v1/managed/hosts":        `{"items":[` + hosts + `]}`,
		"GET /api/v1/managed/hosts/h1":     withFacts(hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{"tier":"web"}`)),
		"GET /api/v1/managed/hosts/h2":     hostJSON("h2", "web-02", 1, "prof-2", "Active", "False", "HostKeyPendingApproval", `{}`),
		"GET /api/v1/managed/hosts/h3": strings.TrimSuffix(hostJSON("h3", "db-01", 2, "prof-1", "Active", "False", "ConnectionFailed", `{}`), "}") +
			`,"facts":{"collectedAt":"2026-11-26T10:00:00Z","osPlatform":"linux","architecture":"arm64","logicalCpus":1}}`,
		"PATCH /api/v1/managed/hosts/h1/labels":      hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{"tier":"web","zone":"a"}`),
		"DELETE /api/v1/managed/hosts/h1":            ``,
		"GET /api/v1/managed/operations":             `{"items":[{"id":"4k2p9x1a-0000-7000-8000-000000000001","state":"Succeeded","createdAt":"2026-11-26T10:00:00Z","targets":{}}]}`,
		"GET /api/v1/managed/access-profiles/prof-1": `{"id":"prof-1","name":"agents","currentRevision":1,"spec":{"connectorKind":"agent"}}`,
		"GET /api/v1/managed/access-profiles/prof-2": `{"id":"prof-2","name":"deploy","currentRevision":1,"spec":{"connectorKind":"ssh"}}`,
	}
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))

			return
		}
		if body == "" {
			w.WriteHeader(http.StatusNoContent)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
}

// withFacts adds the facts a single host read returns. The kernel carries a
// terminal escape: facts are host-reported text.
func withFacts(host string) string {
	return strings.TrimSuffix(host, "}") + `,"facts":{"collectedAt":"2026-11-26T10:00:00Z","osPlatform":"linux","osName":"Ubuntu",` +
		`"osVersion":"24.04","kernel":"6.8.0\u001b[31m","architecture":"amd64","logicalCpus":4,` +
		`"memory":{"totalBytes":8589934592,"availableBytes":3221225472},"rootFs":{"totalBytes":1000,"availableBytes":512},` +
		`"disks":[{"mount":"/data\u001b[31m","device":"/dev/sdb1","filesystem":"xfs","totalBytes":2048,"availableBytes":1024}],` +
		`"interfaces":[{"name":"eth0","mac":"02:00:00:00:00:01","up":true,"addresses":["10.0.0.5/24","2001:db8::5/64"]},{"name":"eth1\u001b[31m","up":false}],` +
		`"custom":{"role":"web\u001b[31m","rack":"r1"},"customTruncated":true}}`
}

func TestHostsShowFacts(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "hosts", "show", "web-01")
	if got.code != 0 {
		t.Fatalf("show = %+v", got)
	}
	collected := time.Date(2026, 11, 26, 10, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")
	for _, want := range []string{"collected " + collected, "Ubuntu 24.04 (linux)", "amd64", "3.0 GiB free of 8.0 GiB", "512 B free of 1000 B",
		"1.0 KiB free of 2.0 KiB (xfs /dev/sdb1)", "eth0: up, 02:00:00:00:00:01, 10.0.0.5/24 2001:db8::5/64", ": down", "rack=r1", "role=web", "left some input out"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("missing %q in:\n%s", want, got.stdout)
		}
	}
	if strings.ContainsRune(got.stdout, '\x1b') {
		t.Errorf("a fact reached the terminal unsanitised: %q", got.stdout)
	}
}

func TestHostsShowAbsentFacts(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	none := execute(t, nil, "", "--config", config, "hosts", "show", "web-02")
	if none.code != 0 || !strings.Contains(none.stdout, "none reported") || strings.Contains(none.stdout, "Kernel") {
		t.Fatalf("show without facts = %+v", none)
	}
	asJSON := execute(t, nil, "", "--config", config, "hosts", "show", "web-02", "-o", "json")
	if asJSON.code != 0 || !strings.Contains(asJSON.stdout, `"facts": null`) {
		t.Fatalf("-o json without facts = %+v", asJSON)
	}
	bare := execute(t, nil, "", "--config", config, "hosts", "show", "db-01")
	if bare.code != 0 || !strings.Contains(bare.stdout, "Disks:         not reported") ||
		!strings.Contains(bare.stdout, "Interfaces:    not reported") {
		t.Fatalf("show without capacities = %+v", bare)
	}
}

func TestHostsListMapsReadiness(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "hosts")
	if got.code != 0 {
		t.Fatalf("hosts = %+v", got)
	}
	want := map[string]string{
		"web-01": "ready", "web-02": "waiting for key approval", "db-01": "cannot connect",
		"odd-01": "needs attention", "chg-01": "key changed", "new-01": "checking",
		"lab-01": "cannot connect",
	}
	for host, status := range want {
		found := false
		for _, line := range dataLines(got.stdout) {
			if strings.HasPrefix(line, host) {
				found = strings.Contains(line, status)
			}
		}
		if !found {
			t.Fatalf("%s is not %q in:\n%s", host, status, got.stdout)
		}
	}
	if !strings.Contains(got.stdout, "tier=web") || !strings.Contains(got.stdout, "production") || !strings.Contains(got.stdout, "ssh") ||
		!strings.Contains(got.stdout, "agent") {
		t.Fatalf("columns missing:\n%s", got.stdout)
	}

	ready := execute(t, nil, "", "--config", config, "hosts", "--status", "ready", "-q")
	if strings.TrimSpace(ready.stdout) != "web-01" {
		t.Fatalf("--status ready = %+v", ready)
	}
	if named := execute(t, nil, "", "--config", config, "hosts", "--status", "ready", "-o", "name"); named.stdout != ready.stdout || named.code != 0 {
		t.Fatalf("-o name = %+v, want the same as -q: %+v", named, ready)
	}
	attention := execute(t, nil, "", "--config", config, "hosts", "--status", "attention", "-q")
	if len(dataLines(attention.stdout)) != 6 || strings.Contains(attention.stdout, "web-01") {
		t.Fatalf("--status attention = %+v", attention)
	}
	if bad := execute(t, nil, "", "--config", config, "hosts", "--status", "fine"); bad.code != clierr.ExitUsage {
		t.Fatalf("bad --status = %+v", bad)
	}
	if doc := execute(t, nil, "", "--config", config, "hosts", "-o", "json"); !strings.Contains(doc.stdout, `"metadata"`) {
		t.Fatalf("-o json keeps API names: %+v", doc)
	}
}

func TestHostsShowAndListTheLastCheck(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")
	checked := time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC).Local().Format("2006-01-02 15:04")

	if got := execute(t, nil, "", "--config", config, "hosts"); !strings.Contains(got.stdout, "CHECKED") || !strings.Contains(got.stdout, checked) {
		t.Fatalf("hosts lacks the last check %q:\n%s", checked, got.stdout)
	}
	if got := execute(t, nil, "", "--config", config, "hosts", "show", "web-01"); !strings.Contains(got.stdout, "Last check:    "+checked) {
		t.Fatalf("show lacks the last check %q:\n%s", checked, got.stdout)
	}
}

func TestHostsShowSeparatesTheThings(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "hosts", "show", "web-01")
	for _, want := range []string{"Status:", "ready", "production", "web-01.example:22", "ssh", "tier=web",
		"ssh-ed25519 SHA256:trusted (trusted)", "ssh-rsa SHA256:other (not trusted)", "r-4k2p9x1a Succeeded"} {
		if !strings.Contains(got.stdout, want) {
			t.Fatalf("show lacks %q:\n%s", want, got.stdout)
		}
	}
	if missing := execute(t, nil, "", "--config", config, "hosts", "show", "nope"); missing.code != clierr.ExitNotFound || !strings.Contains(missing.stderr, "Next:  machinarchy hosts\n") {
		t.Fatalf("show unknown = %+v", missing)
	}
	// The host may be in another environment than the chosen one.
	if missing := execute(t, nil, "", "--config", config, "hosts", "show", "nope", "--env", "staging"); missing.code != clierr.ExitNotFound ||
		!strings.Contains(missing.stderr, `"nope" was not found in env staging`) || !strings.Contains(missing.stderr, "Next:  machinarchy hosts --env any\n") {
		t.Fatalf("show in the wrong env = %+v", missing)
	}
}

func TestHostsTagValidatesAndSendsTheWholeSet(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "hosts", "tag", "web-01", "zone=a", "tier-")
	body := server.body(http.MethodPatch, "/api/v1/managed/hosts/h1/labels")
	if got.code != 0 || !strings.Contains(body, `"zone":"a"`) || strings.Contains(body, `"tier"`) {
		t.Fatalf("tag = %+v, body %s", got, body)
	}
	for _, args := range [][]string{{"name=x"}, {"bad key=1"}, {"k=-bad"}, {"a=1", "a-"}, {"nokeyvalue"}} {
		bad := execute(t, nil, "", append([]string{"--config", config, "hosts", "tag", "web-01"}, args...)...)
		if bad.code != clierr.ExitUsage {
			t.Fatalf("tag %v = %+v", args, bad)
		}
	}
}

func TestHostsRemoveIsInventoryOnlyAndGuarded(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")

	if got := execute(t, nil, "", "--config", config, "hosts", "remove", "web-01", "--yes"); got.code != clierr.ExitUsage || server.saw(http.MethodDelete, "/api/v1/managed/hosts/h1") {
		t.Fatalf("--yes alone = %+v", got)
	}
	got := execute(t, nil, "", "--config", config, "hosts", "remove", "web-01", "--confirm", "web-01")
	if got.code != 0 || !server.saw(http.MethodDelete, "/api/v1/managed/hosts/h1") ||
		!strings.Contains(got.stdout, "Not done") || !strings.Contains(got.stdout, "machine was not touched") {
		t.Fatalf("remove = %+v", got)
	}
	// What is left on the machine has a page of its own, and it is there.
	const page = "docs/user/remove-from-host.md"
	if !strings.Contains(got.stdout, "https://github.com/machinarchy/machinarchy/blob/main/"+page) {
		t.Fatalf("remove does not name the page: %s", got.stdout)
	}
	if _, err := os.Stat("../../../" + page); err != nil {
		t.Fatal(err)
	}
}

func TestHostsInProtectedEnvNeedTheEnvName(t *testing.T) {
	server := hostsGroupServer(t)
	config := writeConfig(t, server.URL, "tok")
	if got := execute(t, nil, "", "--config", config, "envs", "add", "production", "--protected", "--yes"); got.code != 0 {
		t.Fatalf("envs add = %+v", got)
	}

	if got := execute(t, nil, "", "--config", config, "hosts", "remove", "web-01", "--confirm", "web-01"); got.code != clierr.ExitUsage ||
		server.saw(http.MethodDelete, "/api/v1/managed/hosts/h1") {
		t.Fatalf("protected remove without --confirm-env = %+v", got)
	}
	if got := execute(t, nil, "", "--config", config, "hosts", "tag", "web-01", "a=b"); got.code != clierr.ExitUsage ||
		server.saw(http.MethodPatch, "/api/v1/managed/hosts/h1/labels") {
		t.Fatalf("protected tag without --confirm-env = %+v", got)
	}
	if got := execute(t, nil, "", "--config", config, "hosts", "remove", "web-01", "--confirm", "web-01", "--confirm-env", "production"); got.code != 0 {
		t.Fatalf("protected remove with both = %+v", got)
	}
	// An unprotected env is not asked.
	if got := execute(t, nil, "", "--config", config, "hosts", "remove", "db-01", "--confirm", "db-01"); got.code == clierr.ExitUsage &&
		strings.Contains(got.stderr, "protected") {
		t.Fatalf("unprotected env asked for the env name: %+v", got)
	}
}

func TestHostsMove(t *testing.T) {
	var mu sync.Mutex
	environment, ignore := 1, false
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":""},{"id":2,"name":"staging","description":""}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + hostJSON("h1", "web-01", environment, "prof-2", "Active", "True", "Ready", `{}`) + `]}`))
		case "GET /api/v1/managed/hosts/h1":
			_, _ = w.Write([]byte(hostJSON("h1", "web-01", environment, "prof-2", "Active", "True", "Ready", `{}`)))
		case "PUT /api/v1/managed/hosts/h1":
			var body struct {
				Revision      uint64 `json:"revision"`
				EnvironmentID int    `json:"environmentId"`
			}
			server.mu.Lock() // the server helper already read the body; it keeps a copy
			_ = json.Unmarshal(server.requests[len(server.requests)-1].Body, &body)
			server.mu.Unlock()
			if body.Revision != 4 {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"conflict","code":"conflict"}`))
				return
			}
			if !ignore {
				environment = body.EnvironmentID
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	config := writeConfig(t, server.URL, "tok")

	if noEnv := execute(t, nil, "", "--config", config, "hosts", "move", "web-01"); noEnv.code != clierr.ExitUsage {
		t.Fatalf("move without --env = %+v", noEnv)
	}
	if got := execute(t, nil, "", "--config", config, "hosts", "move", "web-01", "--env", "nope"); got.code != clierr.ExitNotFound || server.saw(http.MethodPut, "/api/v1/managed/hosts/h1") {
		t.Fatalf("move to unknown env = %+v", got)
	}
	if got := execute(t, nil, "", "--config", config, "hosts", "move", "web-01", "--env", "production"); got.code != 0 || !strings.Contains(got.stdout, "already in") || server.saw(http.MethodPut, "/api/v1/managed/hosts/h1") {
		t.Fatalf("move to the same env = %+v", got)
	}
	mu.Lock()
	ignore = true
	mu.Unlock()
	if got := execute(t, nil, "", "--config", config, "hosts", "move", "web-01", "--env", "staging"); got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "cannot move hosts between envs") {
		t.Fatalf("old server = %+v", got)
	}
	mu.Lock()
	ignore = false
	mu.Unlock()
	if got := execute(t, nil, "", "--config", config, "hosts", "move", "web-01", "--env", "staging"); got.code != 0 || !strings.Contains(got.stdout, "Moved web-01 to staging") {
		t.Fatalf("move = %+v", got)
	}
}
