package commands_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
)

func TestTemplateFromRun(t *testing.T) {
	const templates = "/api/v1/managed/run-templates"
	const operations = "/api/v1/managed/operations"
	id := runID("9a1b2c3d", 1)
	program := func(change func(*api.Operation), argv ...string) api.Operation {
		op := operation(id, "Succeeded", target("web-01", "Succeeded", exit(0), "", ""), target("web-02", "Succeeded", exit(0), "", ""))
		op.Spec.Work = api.ProgramWork(api.RunSpec{Argv: argv, TimeoutSeconds: 90, Concurrency: 3,
			Retry: &api.RetrySpec{MaxAttempts: 2, BackoffSeconds: 10}})
		if change != nil {
			change(&op)
		}

		return op
	}
	plain := program(nil, "systemctl", "restart", "nginx")
	const saved = `{"name":"restart","spec":{"program":"systemctl","args":[{"value":"restart"},{"value":"nginx"}],` +
		`"timeoutSeconds":90,"concurrency":3,"retry":{"maxAttempts":2,"backoffSeconds":10}}}`
	const secretWarning = "Do not save one that holds a secret"

	cases := []struct {
		name string
		run  api.Operation
		args []string
		code int
		post string // the whole body; empty when nothing may be created
		want []string
		deny []string
	}{
		{name: "saves the program, limits and retry, and no hosts", run: plain, args: []string{"--yes"}, post: saved,
			want: []string{"program: systemctl", "value: nginx", "timeoutSeconds: 90", "concurrency: 3", "maxAttempts: 2",
				secretWarning, "No default hosts", "Created template restart"},
			deny: []string{"web-01", "--detach"}},
		{name: "shows it and asks first", run: plain, code: 2, want: []string{"program: systemctl", secretWarning, "--yes"}},
		{name: "hosts when asked", run: plain, args: []string{"--with-hosts", "--yes"},
			post: strings.Replace(saved, `"timeoutSeconds"`, `"targets":{"include":["web-01","web-02"]},"timeoutSeconds"`, 1),
			want: []string{"- web-01"}, deny: []string{"No default hosts"}},
		{name: "odd arguments stay whole", run: program(nil, "sh", "-c", "", "ls **/*.log | wc -l\n\x1b[2J"), args: []string{"--yes"},
			post: `{"name":"restart","spec":{"program":"sh","args":[{"value":"-c"},{"value":""},{"value":"ls **/*.log | wc -l\n\u001b[2J"}],` +
				`"timeoutSeconds":90,"concurrency":3,"retry":{"maxAttempts":2,"backoffSeconds":10}}}`},
		{name: "a detached run says what is not kept", run: program(func(op *api.Operation) {
			op.Spec.Work = api.ProgramWork(api.RunSpec{Argv: []string{"apt-get", "upgrade"}, TimeoutSeconds: 7200, Detach: true})
		}), args: []string{"--yes"},
			post: `{"name":"restart","spec":{"program":"apt-get","args":[{"value":"upgrade"}],"timeoutSeconds":7200}}`,
			want: []string{"add --detach"}},

		{name: "a hidden command", run: program(nil), args: []string{"--yes"}, code: 3, want: []string{"hidden from you", "runs:execute"}},
		{name: "a masked argument", run: program(nil, "mysql", "-uroot", "--password=*******"), args: []string{"--yes"}, code: 2,
			want: []string{"part 3", "masked"}, deny: []string{"--password"}},
		{name: "a masked program", run: program(nil, "****"), args: []string{"--yes"}, code: 2, want: []string{"part 1", "masked"}},
		{name: "a run that came from a template", run: program(func(op *api.Operation) {
			op.Spec.Template = &api.RunTemplateRef{ID: "t1", Name: "restart-web" + "\x1b[2J", Revision: 4}
		}, "systemctl", "restart", "nginx"), args: []string{"--yes"}, code: 2, want: []string{"restart-web", "revision 4"}},
		{name: "a template's run with a hidden command", run: program(func(op *api.Operation) {
			op.Spec.Template = &api.RunTemplateRef{ID: "t1", Name: "restart-web", Revision: 4}
		}), args: []string{"--yes"}, code: 2, want: []string{"restart-web"}},
		{name: "not a program", run: program(func(op *api.Operation) {
			op.Spec.Work = api.Work{Task: api.TaskSpec{Name: "system.facts", TimeoutSeconds: 60}}
		}), args: []string{"--yes"}, code: 2, want: []string{"system.facts", "only a program"}},
		{name: "no hosts to save", run: program(func(op *api.Operation) { op.Status.Targets = nil }, "uptime"),
			args: []string{"--with-hosts", "--yes"}, code: 2, want: []string{"no hosts"}},
		{name: "a file and a run", run: plain, args: []string{"--file", "x.yaml", "--yes"}, code: 2, want: []string{"from-run"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + operations:
					jsonReply(http.StatusOK, `{"items":[{"id":"`+id+`","task":"exec.run","state":"Succeeded"}]}`)(w, r)
				case "GET " + operations + "/" + id:
					body, err := json.Marshal(tc.run)
					if err != nil {
						t.Error(err)
					}
					jsonReply(http.StatusOK, string(body))(w, r)
				case "POST " + templates:
					jsonReply(http.StatusCreated, `{"id":"t1","name":"restart","latestRevision":1}`)(w, r)
				default:
					http.NotFound(w, r)
				}
			})
			args := []string{"--config", writeConfig(t, server.URL, "tok"), "templates", "create", "restart", "--from-run", "r-9a1b2c3d"}
			result := execute(t, nil, "", append(args, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			server.mu.Lock()
			defer server.mu.Unlock()
			var posts []string
			for _, request := range server.requests {
				if request.Method == http.MethodPost {
					posts = append(posts, request.Path+" "+strings.TrimSpace(string(request.Body)))
				}
			}
			var want []string
			if tc.post != "" {
				want = []string{templates + " " + tc.post}
			}
			if !slices.Equal(posts, want) {
				t.Errorf("posts = %q, want %q", posts, want)
			}
			for _, text := range tc.want {
				if !strings.Contains(all, text) {
					t.Errorf("missing %q in:\n%s", text, all)
				}
			}
			for _, text := range append(tc.deny, "\x1b[2J") {
				if strings.Contains(all, text) {
					t.Errorf("unexpected %q in:\n%s", text, all)
				}
			}
		})
	}
}

func TestTemplateFromRunFlags(t *testing.T) {
	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"hosts without a run": {[]string{"--with-hosts", "--file", "x.yaml"}, "--from-run"},
		"not a run ID":        {[]string{"--from-run", "../x"}, "not a run ID"},
		"an empty run ID":     {[]string{"--from-run", ""}, "not a run ID"},
		"neither":             {nil, "--file"},
	} {
		t.Run(name, func(t *testing.T) {
			server := newAPIServer(t, http.NotFound)
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok"), "templates", "create", "restart"}, c.args...)...)
			if result.code != 2 || !strings.Contains(result.stderr, c.want) {
				t.Errorf("exit %d, want 2 and %q:\n%s", result.code, c.want, result.stderr)
			}
			if server.mu.Lock(); len(server.requests) != 0 {
				t.Errorf("%d requests, want none", len(server.requests))
			}
			server.mu.Unlock()
		})
	}
}
