package commands_test

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

func TestAssignmentAllowListCommand(t *testing.T) {
	const lines = "config.observe file /etc/motd\nconfig.observe user deploy\nconfig.apply file /etc/motd\nconfig.apply user deploy\n"
	const list = `{"assignmentId":"a1","name":"web-motd","revision":2,"hosts":[{"hostId":"h1","name":"web-01"},{"hostId":"h2","name":"web-02` + hostile + `"}],` +
		`"lines":["config.observe file /etc/motd","config.observe user deploy","config.apply file /etc/motd","config.apply user deploy"],"usersWithUnknownGroups":["deploy"]}`
	base := configsServer(t)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/config-assignments/a1/allow-list":
			jsonReply(http.StatusOK, list)(w, r)
		case "GET /api/v1/managed/config-assignments/a2/allow-list":
			jsonReply(http.StatusNotFound, `{"error":"Not Found"}`)(w, r)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	})
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) result {
		t.Helper()
		return execute(t, nil, "", append([]string{"--config", config, "assignments", "allow-list"}, args...)...)
	}

	// The lines are alone on stdout, so they can be piped to a host.
	got := run("web-motd")
	if got.code != 0 || got.stdout != lines {
		t.Fatalf("lines = %+v", got)
	}
	for _, want := range []string{"/etc/machinarchy/executor/allow", "2 hosts", "web-01", "web-02", "revision 2", "deploy", "config.apply group NAME"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("notes lack %q: %q", want, got.stderr)
		}
	}
	if strings.ContainsAny(got.stdout+got.stderr, "\x1b\u202e") {
		t.Errorf("unsanitized output: %q", got.stderr)
	}
	if got = run("web-motd", "-q"); got.code != 0 || got.stdout != lines || got.stderr != "" {
		t.Errorf("quiet = %+v", got)
	}
	if got = run("web-motd", "-o", "json"); got.code != 0 || !strings.Contains(got.stdout, `"usersWithUnknownGroups"`) || got.stderr != "" {
		t.Errorf("json = %+v", got)
	}
	// The assignment exists, so a 404 comes from a server without the route.
	if got = run("keys"); got.code != 6 || !strings.Contains(got.stderr, "older server") {
		t.Errorf("older server = %+v", got)
	}
	if got = run("nothing"); got.code != 6 || !strings.Contains(got.stderr, `no assignment "nothing"`) {
		t.Errorf("unknown assignment = %+v", got)
	}
	if got = run("../x"); got.code != 2 {
		t.Errorf("bad name = %+v", got)
	}
}

// A refusing host with the agent gets its lines printed: hosts prepare does not
// change it (ADR-133 §8).
func TestPlanPrintsTheLinesForAnAgentHost(t *testing.T) {
	base := planServer(t, pendingPlan, "Succeeded", planJSON("complete", "", planHostJSON("web-03", "failed", `,"errorClass":"task_not_allowed_on_host"`)))
	for name, tc := range map[string]struct {
		agent bool
		want  []string
	}{
		"agent": {agent: true, want: []string{"web-03 has the agent", "config.apply file /etc/mo\\u{200b}td"}},
		"ssh":   {want: []string{"machinarchy hosts prepare --for a1 --access ENTRY"}},
	} {
		server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/allow-list") {
				jsonReply(http.StatusOK, fmt.Sprintf(`{"assignmentId":"a1","name":"web-motd","revision":2,"lines":["config.apply file /etc/mo\u200btd"],`+
					`"hosts":[{"hostId":"h-web-03","name":"web-03","agent":%t}]}`, tc.agent))(w, r)
				return
			}
			base.Config.Handler.ServeHTTP(w, r)
		})
		got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "assignments", "plan", "--id", "p1")
		for _, want := range tc.want {
			if !strings.Contains(got.stdout+got.stderr, want) {
				t.Errorf("%s: does not say %q:\n%s%s", name, want, got.stdout, got.stderr)
			}
		}
		if !tc.agent && strings.Contains(got.stdout+got.stderr, "has the agent") {
			t.Errorf("%s: %s", name, got.stdout)
		}
	}
}
