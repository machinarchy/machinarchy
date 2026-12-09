package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestDriftCommands(t *testing.T) {
	const drift = `{"assignmentId":"a1","name":"web-motd","state":"drift","assignmentVersion":3,"checkedVersion":3,"checkedAt":"2026-12-09T10:00:00Z",` +
		`"planId":"p1","hosts":[{"hostId":"h1","name":"web-01","state":"drift","driftedItems":["motd"]},` +
		`{"hostId":"h2","name":"web-02","state":"error","errorClass":"unreachable` + hostile + `"}],` +
		`"history":[{"id":"r1","assignmentVersion":3,"planId":"p1","startedAt":"2026-12-09T10:00:00Z","outcome":"observing"},` +
		`{"id":"r0","assignmentVersion":2,"startedAt":"2026-12-09T09:45:00Z","outcome":"refused","message":"no hosts` + hostile + `"}],` +
		`"suspended":[{"hostId":"h1","itemId":"motd","attempts":3,"since":"2026-12-09T10:00:00Z","reason":"drifted again after 3 applies` + hostile + `"}],` +
		`"pauses":[{"id":"p1","kind":"window","startsAt":"2027-01-15T01:00:00Z","endsAt":"2027-01-15T06:00:00Z","reason":"database maintenance` + hostile + `","createdBy":4}],` +
		`"local":[{"hostId":"h1","delivery":"installed","catalogSuspended":true,"expiresAt":"2026-12-09T11:00:00Z","lastRunAt":"2026-12-09T10:00:00Z","lastRunStatus":"succeeded` + hostile + `","failedItems":["motd"]},` +
		`{"hostId":"h2","delivery":"refused","notConvergingLocally":true,"expiresAt":"2026-12-09T11:00:00Z"}]}`
	base := configsServer(t)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/config-assignments/web-motd/drift":
			jsonReply(http.StatusOK, drift)(w, r)
		case "GET /api/v1/managed/config-assignments/keys/drift":
			jsonReply(http.StatusOK, `{"assignmentId":"a2","name":"keys","state":"newer-class","assignmentVersion":1,"hosts":[],"history":[]}`)(w, r)
		case "GET /api/v1/managed/hosts/h1/drift":
			jsonReply(http.StatusOK, `{"hostId":"h1","state":"drift","assignments":[{"assignmentId":"a1","assignmentName":"web-motd","state":"drift",`+
				`"checkedAt":"2026-12-09T10:00:00Z","driftedItems":["motd"],"local":{"hostId":"h1","delivery":"installed","catalogSuspended":true}}]}`)(w, r)
		case "GET /api/v1/managed/hosts/h2/drift":
			jsonReply(http.StatusOK, `{"hostId":"h2","state":"unknown","assignments":[]}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) result {
		t.Helper()
		return execute(t, nil, "", append([]string{"--config", config}, args...)...)
	}

	got := run("assignments", "drift", "web-motd")
	for _, want := range []string{"web-motd: drift", "web-01", "motd", "web-02", "unreachable", "refused", "observing", "Enforcement suspended", "drifted again after 3 applies", "Enforcement paused", "Maintenance window", "database maintenance",
		"Agent-local convergence", "suspended by the agent", "not converging locally"} {
		if got.code != 0 || !strings.Contains(got.stdout, want) {
			t.Errorf("assignments drift lacks %q: %+v", want, got)
		}
	}
	if strings.ContainsAny(got.stdout+got.stderr, "\x1b\u202e") {
		t.Errorf("unsanitized output: %q", got.stdout)
	}
	if got = run("assignments", "drift", "web-motd", "-o", "json"); got.code != 0 || !strings.Contains(got.stdout, `"driftedItems"`) {
		t.Errorf("json = %+v", got)
	}
	// A class this client does not know is never shown as compliant.
	if got = run("assignments", "drift", "keys"); got.code != 0 || !strings.Contains(got.stdout, "keys: unknown") || strings.Contains(got.stdout, "compliant") {
		t.Errorf("unknown class = %+v", got)
	}
	if got = run("assignments", "drift", "../x"); got.code != 2 {
		t.Errorf("bad name = %+v", got)
	}
	if got = run("hosts", "drift", "web-01"); got.code != 0 || !strings.Contains(got.stdout, "web-01: drift") || !strings.Contains(got.stdout, "web-motd") || !strings.Contains(got.stdout, "agent-local convergence suspended by the agent") {
		t.Errorf("hosts drift = %+v", got)
	}
	if got = run("hosts", "drift", "web-02"); got.code != 0 || !strings.Contains(got.stdout, "No drift check has found this host.") {
		t.Errorf("unchecked host = %+v", got)
	}
}
