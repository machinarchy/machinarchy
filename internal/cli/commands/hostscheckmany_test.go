package commands_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

type manyChecks struct {
	mu      sync.Mutex
	running int
	peak    int
	calls   map[string]int
}

// manyCheckServer has four ready hosts and two that are not: web-02 waits for
// its key and db-01 is already being checked. override answers a check itself
// and reports true.
func manyCheckServer(t *testing.T, override func(w http.ResponseWriter, id string, call int) bool) (*apiServer, *manyChecks) {
	t.Helper()
	seen := &manyChecks{calls: map[string]int{}}
	ids := []string{"web-01", "web-02", "db-01", "web-03", "web-04", "web-05"}
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/environments" {
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":""}]`))
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/managed/hosts" {
			var items []string
			for _, id := range ids {
				if r.URL.Query().Get("selector") == "" || strings.HasPrefix(id, "web") {
					items = append(items, hostJSON(id, id, 1, "prof-2", "Active", "True", "Ready", `{}`))
				}
			}
			if r.URL.Query().Get("selector") == "tier=none" {
				items = nil
			}
			_, _ = w.Write([]byte(`{"items":[` + strings.Join(items, ",") + `]}`))
			return
		}
		id := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/v1/managed/hosts/"), "/check")
		seen.mu.Lock()
		seen.calls[id]++
		call := seen.calls[id]
		seen.running++
		seen.peak = max(seen.peak, seen.running)
		seen.mu.Unlock()
		defer func() {
			seen.mu.Lock()
			seen.running--
			seen.mu.Unlock()
		}()
		time.Sleep(20 * time.Millisecond)
		if override != nil && override(w, id, call) {
			return
		}
		switch id {
		case "web-02":
			_, _ = w.Write([]byte(`{"hostId":"web-02","ready":false,"reachable":true,"reason":"HostKeyPendingApproval"}`))
		case "db-01":
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"a check of this host is already running","code":"conflict"}`))
		default:
			_, _ = w.Write([]byte(`{"hostId":"` + id + `","ready":true,"reachable":true,"reason":"SSHVerified"}`))
		}
	})

	return server, seen
}

// Every host gets one line, those that are not ready first, one failure does
// not hide the others, and only a few checks run at once.
func TestHostsCheckAll(t *testing.T) {
	server, seen := manyCheckServer(t, nil)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "check", "--all")
	if got.code != clierr.ExitFailure {
		t.Fatalf("exit = %+v", got)
	}
	lines := strings.Split(strings.TrimSpace(got.stdout), "\n")
	var names []string
	for _, line := range lines[1 : len(lines)-1] {
		names = append(names, strings.Fields(line)[0])
	}
	if want := "db-01 web-02 web-01 web-03 web-04 web-05"; strings.Join(names, " ") != want {
		t.Fatalf("order = %v, want %s\n%s", names, want, got.stdout)
	}
	for _, want := range []string{"not checked", "already running", "HostKeyPendingApproval", "machinarchy hosts trust web-02", "4 ready, 2 not ready"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("stdout lacks %q:\n%s", want, got.stdout)
		}
	}
	if seen.peak < 2 || seen.peak > 4 {
		t.Errorf("checks at once = %d, want 2 to 4", seen.peak)
	}
}

func TestHostsCheckSeveralNamesAndTagged(t *testing.T) {
	server, seen := manyCheckServer(t, nil)
	config := writeConfig(t, server.URL, "tok")
	got := execute(t, nil, "", "--config", config, "hosts", "check", "web-03", "web-01", "web-03")
	if got.code != 0 || !strings.Contains(got.stdout, "2 ready, 0 not ready") || seen.calls["web-03"] != 1 || len(seen.calls) != 2 {
		t.Fatalf("names = %+v calls = %v", got, seen.calls)
	}
	got = execute(t, nil, "", "--config", config, "hosts", "check", "-l", "tier=web", "-o", "json")
	var results []struct {
		Name   string `json:"name"`
		Ready  bool   `json:"ready"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal([]byte(got.stdout), &results); err != nil || len(results) != 5 || results[0].Name != "web-02" || results[0].Ready {
		t.Fatalf("json = %+v: %v", got, err)
	}
}

// A request the server's rate limit refused is sent again, not reported.
func TestHostsCheckWaitsOutTheRateLimit(t *testing.T) {
	server, seen := manyCheckServer(t, func(w http.ResponseWriter, id string, call int) bool {
		if id != "web-01" || call > 1 {
			return false
		}
		w.Header().Set("Retry-After", "1")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = w.Write([]byte(`{"error":"Rate limit exceeded"}`))
		return true
	})
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "check", "web-01", "web-03")
	if got.code != 0 || seen.calls["web-01"] != 2 {
		t.Fatalf("got = %+v calls = %v", got, seen.calls)
	}
}

// A session that ended fails once, as itself, not as a list of hosts.
func TestHostsCheckStopsWhenTheSignInIsRefused(t *testing.T) {
	server, _ := manyCheckServer(t, func(w http.ResponseWriter, _ string, _ int) bool {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"sign in again"}`))
		return true
	})
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "check", "--all")
	if got.code != clierr.ExitAuth || strings.Contains(got.stdout, "web-01") {
		t.Fatalf("got = %+v", got)
	}
}

func TestHostsCheckSelectionUsage(t *testing.T) {
	server, seen := manyCheckServer(t, nil)
	config := writeConfig(t, server.URL, "tok")
	for _, args := range [][]string{
		{}, {"--all", "web-01"}, {"--all", "-l", "tier=web"}, {"-l", "tier=web", "web-01"}, {"-l", " "},
	} {
		got := execute(t, nil, "", append([]string{"--config", config, "hosts", "check"}, args...)...)
		if got.code != clierr.ExitUsage {
			t.Errorf("%v: %+v", args, got)
		}
	}
	// A wrong name stops before any connection; tags that match nothing are
	// not "all reachable".
	for _, args := range [][]string{{"web-01", "nope"}, {"-l", "tier=none"}} {
		got := execute(t, nil, "", append([]string{"--config", config, "hosts", "check"}, args...)...)
		if got.code != clierr.ExitNotFound {
			t.Errorf("%v: %+v", args, got)
		}
	}
	if len(seen.calls) != 0 {
		t.Errorf("checks sent = %v, want none", seen.calls)
	}
}
