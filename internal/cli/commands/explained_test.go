package commands_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

func refusedSignIn(ran string) *api.CodeExplanation {
	return &api.CodeExplanation{Summary: "The host refused\x1b[31m the sign-in.", Ran: ran, Why: "It does not accept this key.",
		Next: "Check the user.", Command: "machinarchy hosts check web-01"}
}

func TestRunResultExplainsAnErrorCode(t *testing.T) {
	fake := newRunFake(fleet("web", 3, 1)...)
	fake.script = func(hosts []api.Host) []api.Operation {
		var done []api.OperationTarget
		for i, host := range hosts {
			failed := target(host.Metadata.Name, "Failed", nil, "", "authentication_failed")
			// The last host was tried twice, so nobody knows about the first try.
			failed.Result.Explanation = refusedSignIn([]string{"no", "no", "unknown"}[i])
			done = append(done, failed)
		}

		return []api.Operation{operation("", "Failed", done...)}
	}
	for _, flags := range [][]string{nil, {"--no-groups"}} {
		args := append([]string{"run", "--on", "tier=web", "--yes"}, flags...)
		got := runCLI(t, fake, runCfg{}, append(args, "--", "uptime")...)
		for _, want := range []string{"authentication_failed", "The host refused", "It does not accept this key.",
			"Ran: no, it did not start", "Ran: unknown, it may have run", "Next: Check the user.", "machinarchy hosts check web-01\n"} {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("%v: stdout lacks %q:\n%s", flags, want, got.stdout)
			}
		}
		if strings.Contains(got.stdout, "\x1b[31m the sign-in") {
			t.Errorf("%v: a control sequence of the server reached the terminal", flags)
		}
	}
	got := runCLI(t, fake, runCfg{}, "run", "--on", "tier=web", "--yes", "-o", "json", "--", "uptime")
	if !strings.Contains(got.stdout, `"errorClass": "authentication_failed"`) || !strings.Contains(got.stdout, `"ran": "no"`) {
		t.Errorf("json = %s", got.stdout)
	}
}

func explainedHost() string {
	return strings.Replace(hostJSON("h1", "web-01", 1, "prof-2", "Active", "False", "ConnectionRefused", `{}`),
		`"reason":"ConnectionRefused"}`, `"reason":"ConnectionRefused","explanation":{"summary":"The host refused the connection.","why":"Nothing accepts SSH there.",`+
			`"next":"Check the port.","command":"machinarchy hosts check web-01"}}`, 1)
}

func TestHostsCheckAndShowExplainAReason(t *testing.T) {
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":""}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + explainedHost() + `]}`))
		case "GET /api/v1/managed/hosts/h1":
			_, _ = w.Write([]byte(explainedHost()))
		case "POST /api/v1/managed/hosts/h1/check":
			_, _ = w.Write([]byte(`{"hostId":"h1","ready":false,"reachable":false,"reason":"ConnectionRefused","explanation":{"summary":"The host refused the connection.","why":"Nothing accepts SSH there.","next":"Check the port.","command":"machinarchy hosts check web-01"}}`))
		default:
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	})
	config := writeConfig(t, server.URL, "tok")
	for name, c := range map[string]struct {
		args []string
		want []string
	}{
		"check one":  {[]string{"check", "web-01"}, []string{"not ready (ConnectionRefused)", "The host refused the connection. Nothing accepts SSH there.", "Next: Check the port."}},
		"check many": {[]string{"check", "--all"}, []string{"The host refused the connection. (ConnectionRefused)"}},
		"show":       {[]string{"show", "web-01"}, []string{"False (ConnectionRefused)", "Nothing accepts SSH there.", "Next: Check the port.", "machinarchy hosts check web-01"}},
		"check json": {[]string{"check", "web-01", "-o", "json"}, []string{`"reason": "ConnectionRefused"`, `"next": "Check the port."`}},
	} {
		got := execute(t, nil, "", append([]string{"--config", config, "hosts"}, c.args...)...)
		for _, want := range c.want {
			if !strings.Contains(got.stdout, want) {
				t.Errorf("%s lacks %q:\n%s\n%s", name, want, got.stdout, got.stderr)
			}
		}
	}
}
