package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

// `hosts trust` on a host with the agent shows who would go on and asks for the
// name of the host (ADR-134 §3).
func TestHostsTrustSettlesASharedAgentIdentity(t *testing.T) {
	const shared = `[{"id":"agent-a","hostname":"web-01","hostId":"h7","sharedSince":"2026-12-29T10:00:00Z","address":"198.51.100.1","otherAddress":"203.0.113.9","canSettle":true}]`
	serve := func(agents string, refuse bool) *apiServer {
		return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case r.Method == "GET" && r.URL.Path == "/api/v1/managed/hosts":
				_, _ = w.Write([]byte(`{"items":[` + agentHostJSON + `]}`))
			case r.Method == "GET" && r.URL.Path == "/api/v1/agents":
				_, _ = w.Write([]byte(`{"items":` + agents + `}`))
			case r.Method == "POST" && r.URL.Path == "/api/v1/managed/hosts/h7/trust-agent":
				if refuse {
					w.WriteHeader(http.StatusConflict)
					_, _ = w.Write([]byte(`{"error":"renewals still came from 198.51.100.1 and 203.0.113.9","code":"agent_on_two_machines"}`))
					return
				}
				_, _ = w.Write([]byte(agentHostJSON))
			default:
				w.WriteHeader(http.StatusNotFound)
				_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
			}
		})
	}
	const route = "/api/v1/managed/hosts/h7/trust-agent"

	server := serve(shared, false)
	got := agentRun(t, server, false, "", "hosts", "trust", "web-01", "--no-input", "--yes")
	if got.code == 0 || server.countOf("POST", route) != 0 {
		t.Fatalf("--yes must not be enough: %+v", got)
	}
	got = agentRun(t, server, false, "", "hosts", "trust", "web-01", "--no-input", "--confirm", "web-01")
	if got.code != 0 || server.countOf("POST", route) != 1 {
		t.Fatalf("trust = %+v", got)
	}
	for _, request := range server.requests {
		if request.Path == route && string(request.Body) != `{"agentId":"agent-a","expectedAddress":"198.51.100.1","expectedRevision":1}` {
			t.Errorf("sent %s", request.Body)
		}
	}
	for _, want := range []string{"web-01", "198.51.100.1", "203.0.113.9"} {
		if !strings.Contains(got.stdout+got.stderr, want) {
			t.Errorf("output lacks %q: %+v", want, got)
		}
	}

	server = serve(shared, true)
	got = agentRun(t, server, false, "", "hosts", "trust", "web-01", "--no-input", "--confirm", "web-01")
	if got.code == 0 || !strings.Contains(got.stderr, "203.0.113.9") {
		t.Fatalf("refusal = %+v", got)
	}

	// While both report, neither is offered and nothing is asked.
	server = serve(strings.Replace(shared, `,"canSettle":true`, "", 1), false)
	got = agentRun(t, server, false, "", "hosts", "trust", "web-01", "--no-input", "--confirm", "web-01")
	if got.code == 0 || server.countOf("POST", route) != 0 || strings.Contains(got.stdout, "Would go on") ||
		!strings.Contains(got.stderr, "198.51.100.1") || !strings.Contains(got.stderr, "203.0.113.9") {
		t.Fatalf("while both report = %+v", got)
	}

	server = serve(`[{"id":"agent-a","hostname":"web-01","hostId":"h7"}]`, false)
	got = agentRun(t, server, false, "", "hosts", "trust", "web-01", "--no-input", "--confirm", "web-01")
	if got.code != 2 || server.countOf("POST", route) != 0 || !strings.Contains(got.stderr, "nothing to settle") {
		t.Fatalf("an agent nobody shares = %+v", got)
	}
}
