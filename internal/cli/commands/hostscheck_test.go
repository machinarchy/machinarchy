package commands_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func checkServer(t *testing.T, answer string, status int) *apiServer {
	t.Helper()
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":""}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + hostJSON("h1", "web-01", 1, "prof-2", "Active", "True", "Ready", `{}`) + `]}`))
		case "POST /api/v1/managed/hosts/h1/check":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(answer))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
}

func TestHostsCheckReady(t *testing.T) {
	server := checkServer(t, `{"hostId":"h1","ready":true,"reachable":true,"reason":"SSHVerified","checkedAt":"2026-11-27T10:00:00Z"}`, 200)
	config := writeConfig(t, server.URL, "tok")
	got := execute(t, nil, "", "--config", config, "hosts", "check", "web-01")
	if got.code != 0 || !strings.Contains(got.stdout, "web-01: ready (SSHVerified)") {
		t.Fatalf("check = %+v", got)
	}
	if last := server.last(t); last.Method != http.MethodPost || last.Path != "/api/v1/managed/hosts/h1/check" || len(last.Body) != 0 {
		t.Fatalf("request = %+v", last)
	}
	asJSON := execute(t, nil, "", "--config", config, "hosts", "check", "web-01", "-o", "json")
	if asJSON.code != 0 || !strings.Contains(asJSON.stdout, `"reason": "SSHVerified"`) {
		t.Fatalf("json = %+v", asJSON)
	}
}

// Each step has its line; the check stops at the first that failed.
func TestHostsCheckShowsEachStep(t *testing.T) {
	const failedPort = `{"hostId":"h1","ready":false,"reason":"ConnectionRefused","explanation":{"summary":"The host refused the connection.","why":"W.","next":"Check the port."},"steps":[` +
		`{"name":"address","state":"ok"},{"name":"port","state":"failed","reason":"ConnectionRefused","explanation":{"summary":"The host refused the connection.","why":"W.","next":"Check the port."}},` +
		`{"name":"hostKey","state":"notChecked"},{"name":"login","state":"notChecked"},{"name":"executor","state":"notChecked"}]}`
	const ready = `{"hostId":"h1","ready":true,"reachable":true,"reason":"SSHVerified","steps":[` +
		`{"name":"address","state":"ok"},{"name":"port","state":"ok"},{"name":"hostKey","state":"ok"},{"name":"login","state":"ok"},`
	for name, c := range map[string]struct {
		answer string
		code   int
		want   []string
		never  string
	}{
		"failed port": {failedPort, clierr.ExitFailure, []string{"  ok           Address\n", "  failed       Port (ConnectionRefused)\n", "  not checked  Host key\n",
			"  not checked  Sign-in\n", "  not checked  Executor\n", "Next: Check the port."}, "nothing has run"},
		"nothing has run": {ready + `{"name":"executor","state":"notChecked"}]}`, 0, []string{"  not checked  Executor, nothing has run on this host yet\n"}, "failed"},
		"executor works":  {ready + `{"name":"executor","state":"ok","reason":"ExecutorInstalled","lastKnownAt":"2020-01-01T00:00:00Z"}]}`, 0, []string{"  ok           Executor, last known "}, "failed"},
		"executor broken": {ready + `{"name":"executor","state":"failed","reason":"ExecutorToolMissing","lastKnownAt":"2020-01-01T00:00:00Z",` +
			`"explanation":{"summary":"Commands cannot run on this host yet.","why":"It lacks gzip.","next":"Install it.","command":"machinarchy hosts show web-01"}}]}`, 0,
			[]string{"  failed       Executor (ExecutorToolMissing), last known ", "    Next: Install it.\n", "    machinarchy hosts show web-01\n"}, "not checked"},
	} {
		got := execute(t, nil, "", "--config", writeConfig(t, checkServer(t, c.answer, 200).URL, "tok"), "hosts", "check", "web-01")
		if got.code != c.code || strings.Contains(got.stdout, c.never) || strings.Count(got.stdout, "Next:") > 1 {
			t.Errorf("%s: %+v", name, got)
		}
		for _, want := range c.want {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("%s lacks %q:\n%s", name, want, got.stdout)
			}
		}
	}
}

// A host that is not ready exits non-zero, and a changed key points at the
// stricter --replace step, never at a command that trusts it.
func TestHostsCheckNotReadyFailsAndNamesTheNextStep(t *testing.T) {
	for reason, next := range map[string]string{
		"HostKeyChanged":         "hosts trust web-01 --replace",
		"HostKeyPendingApproval": "hosts trust web-01",
		"AuthenticationFailed":   "hosts show web-01",
	} {
		server := checkServer(t, `{"hostId":"h1","ready":false,"reachable":true,"reason":"`+reason+`","message":"nothing was sent"}`, 200)
		got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "check", "web-01")
		if got.code != clierr.ExitFailure || !strings.Contains(got.stdout, "not ready ("+reason+")") || !strings.Contains(got.stderr, next) {
			t.Errorf("%s: %+v", reason, got)
		}
		if strings.Contains(got.stderr, "--yes") {
			t.Errorf("%s: next step must not skip the question: %s", reason, got.stderr)
		}
	}
}

func TestHostsCheckServerRefusals(t *testing.T) {
	for status, want := range map[int]int{403: clierr.ExitAuth, 409: clierr.ExitConflict} {
		server := checkServer(t, `{"error":"no","code":"x"}`, status)
		got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "check", "web-01")
		if got.code == 0 {
			t.Errorf("status %d: exit 0, want an error (%d)", status, want)
		}
	}
	got := execute(t, nil, "", "--config", writeConfig(t, "http://127.0.0.1:1", "tok"), "hosts", "check")
	if got.code != clierr.ExitUsage {
		t.Errorf("missing NAME: %+v", got)
	}
}
