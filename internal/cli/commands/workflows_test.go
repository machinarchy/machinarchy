package commands_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const workflowRunID = "9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10"

func workflowRunJSON(state string) string {
	waiting := ""
	if state == "pending_approval" {
		waiting = `"waitingStep":"confirm",`
	}
	return `{"id":"` + workflowRunID + `","workflowId":"w1","workflowName":"maintain","workflowVersion":2,"state":"` + state + `",` + waiting +
		`"reason":"too many` + hostile + `","batchSize":1,"failureThreshold":1,"batch":1,"failures":1,"totalFailures":1,` +
		`"createdAt":"2026-12-02T10:00:00Z","updatedAt":"2026-12-02T10:00:00Z","expiresAt":"2026-12-03T10:00:00Z",` +
		`"batches":[{"number":1,"state":"running","hosts":1,"failed":1}],` +
		`"hosts":[{"hostId":"h1","name":"web-01","batch":1,"state":"failed","errorClass":"timeout"}],` +
		`"stages":[{"number":1,"parallel":true,"failed":1,"steps":[{"id":"stop","kind":"run",` +
		`"hosts":[{"hostId":"h1","state":"failed","errorClass":"timeout"}],` +
		`"compensation":[{"id":"undo","kind":"run","hosts":[{"hostId":"h1","state":"succeeded"}]}]},{"id":"confirm","kind":"approval"}]}]}`
}

// What can cut the connection is said when a workflow is stored, and again to
// whoever decides a run of it.
func TestWorkflowsSayWhenACommandNeedsCare(t *testing.T) {
	const workflows = "/api/v1/managed/workflows"
	file := filepath.Join(t.TempDir(), "maintain.yaml")
	document := `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: look, kind: run, argv: [uptime]}
      - {id: restart, kind: run, argv: [sudo, reboot]}
  - steps:
      - id: stop
        kind: capability
        task: service.control
        input: {service: ssh.service, action: stop}
        when: {hostMatches: {selector: tier=web}}
        compensate:
          - {id: "wipe\e[2J", kind: run, argv: [rm, -r, /srv/data]}
`
	if err := os.WriteFile(file, []byte(document), 0o600); err != nil {
		t.Fatal(err)
	}
	stored := `{"workflowId":"w1","number":2,"document":{"stages":[{"steps":[{"id":"look","kind":"run","argv":["uptime"]},{"id":"restart","kind":"run","argv":["reboot"]}]}]}}`
	hidden := `{"workflowId":"w1","number":2,"document":{"stages":[{"steps":[{"id":"restart","kind":"run"}]}]}}`
	server := func(state, version string) *apiServer {
		return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "POST " + workflows, "GET " + workflows + "/maintain":
				jsonReply(http.StatusCreated, `{"id":"w1","name":"maintain","latestVersion":2}`)(w, r)
			case "POST " + workflows + "/w1/versions":
				jsonReply(http.StatusCreated, `{"workflowId":"w1","number":3}`)(w, r)
			case "GET " + workflows + "/w1/versions/2":
				if version == "" {
					jsonReply(http.StatusInternalServerError, `{"error":"no"}`)(w, r)
					return
				}
				jsonReply(http.StatusOK, version)(w, r)
			case "GET /api/v1/managed/workflow-runs/" + workflowRunID:
				jsonReply(http.StatusOK, workflowRunJSON(state))(w, r)
			default:
				http.NotFound(w, r)
			}
		})
	}
	for _, verb := range []string{"create", "publish"} {
		s := server("", stored)
		got := execute(t, nil, "", "--config", writeConfig(t, s.URL, "tok"), "workflows", verb, "maintain", "--file", file)
		for _, want := range []string{
			"Careful, step restart: This restarts the hosts. The connection ends with it",
			"Careful, step stop: This can cut the connection to the hosts.",
			"This deletes data on the hosts. It cannot be undone.",
		} {
			if got.code != 0 || !strings.Contains(got.stderr, want) {
				t.Errorf("%s = %+v, want %q", verb, got, want)
			}
		}
		if strings.Contains(got.stderr, "step look") || strings.Contains(got.stderr, "\x1b") || strings.Contains(got.stdout, "Careful") {
			t.Errorf("%s = %+v", verb, got)
		}
	}
	for _, tc := range []struct {
		state, version string
		careful        bool
	}{{"pending_approval", stored, true}, {"running", stored, false}, {"pending_approval", hidden, false}, {"pending_approval", "", false}} {
		s := server(tc.state, tc.version)
		got := execute(t, nil, "", "--config", writeConfig(t, s.URL, "tok"), "workflows", "status", workflowRunID)
		if got.code != 0 || strings.Contains(got.stdout, "Careful, step restart: This restarts web-01.") != tc.careful || !strings.Contains(got.stdout, "Stage 1") {
			t.Errorf("status %s with %q = %+v", tc.state, tc.version, got)
		}
	}
}

func TestWorkflows(t *testing.T) {
	const workflows = "/api/v1/managed/workflows"
	const run = "/api/v1/managed/workflow-runs/" + workflowRunID
	workflow := `{"id":"w1","name":"maintain","latestVersion":2,"createdAt":"2026-12-02T10:00:00Z","createdBy":7}`
	file := filepath.Join(t.TempDir(), "maintain.yaml")
	if err := os.WriteFile(file, []byte("apiVersion: machinarchy.io/workflow/v1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		state string
		args  []string
		code  int
		posts []string
		want  []string
	}{
		{name: "list", args: []string{"workflows"}, want: []string{"maintain", "VERSION"}},
		{name: "create", args: []string{"workflows", "create", "maintain", "--file", file},
			posts: []string{workflows + ` "name":"maintain"`}, want: []string{"Created workflow maintain"}},
		{name: "publish", args: []string{"workflows", "publish", "maintain", "--file", file},
			posts: []string{workflows + `/w1/versions "expectedVersion":2`}, want: []string{"Published version 3"}},
		{name: "show", args: []string{"workflows", "show", "maintain"}, want: []string{"2 of 2", "machinarchy.io/workflow/v1"}},
		{name: "history", args: []string{"workflows", "runs", "maintain"}, want: []string{workflowRunID, "completed"}},
		{name: "start asks first", args: []string{"workflows", "start", "maintain", "--on", "web-01", "--batch-size", "1"}, code: 2,
			want: []string{"--yes"}},
		{name: "start", state: "running", args: []string{"workflows", "start", "maintain", "--on", "web-01", "--batch-size", "1", "--yes", "--confirm-env", "production"},
			posts: []string{workflows + `/w1/runs "version":2,"hostIds":["h1"],"batchSize":1`}, want: []string{"workflows status " + workflowRunID}},
		{name: "start held for approval", state: "pending_approval",
			args: []string{"workflows", "start", "maintain", "--on", "web-01", "--batch-size", "1", "--yes", "--confirm-env", "production"},
			code: 10, posts: []string{workflows + "/w1/runs"}, want: []string{"workflows approve " + workflowRunID + " --step confirm"}},
		{name: "start without hosts", args: []string{"workflows", "start", "maintain", "--batch-size", "1"}, code: 2},
		{name: "start without batches", args: []string{"workflows", "start", "maintain", "--on", "web-01"}, code: 2},
		{name: "status", state: "paused", args: []string{"workflows", "status", workflowRunID},
			want: []string{"paused", "Reason: too many", "Stage 1 (parallel)", "stop (run): 1 failed", "failed: web-01 (timeout)",
				"compensation undo (run): 1 succeeded", "confirm (approval): not started"}},
		{name: "pause", state: "running", args: []string{"workflows", "pause", workflowRunID}, posts: []string{run + "/pause"}},
		{name: "abort", state: "running", args: []string{"workflows", "abort", workflowRunID}, posts: []string{run + "/abort"}},
		{name: "resume asks first", state: "paused", args: []string{"workflows", "resume", workflowRunID}, code: 2, want: []string{"--yes"}},
		{name: "resume", state: "paused", args: []string{"workflows", "resume", workflowRunID, "--yes", "--confirm-env", "production"},
			posts: []string{run + "/resume"}},
		{name: "approve a step", state: "running", args: []string{"workflows", "approve", workflowRunID, "--step", "confirm"},
			posts: []string{run + `/approve {"stepId":"confirm"}`}},
		{name: "reject before the first step", state: "aborted", args: []string{"workflows", "reject", workflowRunID},
			posts: []string{run + "/reject"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := configsServer(t)
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + workflows:
					jsonReply(http.StatusOK, `{"items":[`+workflow+`]}`)(w, r)
				case "POST " + workflows:
					jsonReply(http.StatusCreated, workflow)(w, r)
				case "GET " + workflows + "/maintain":
					jsonReply(http.StatusOK, workflow)(w, r)
				case "POST " + workflows + "/w1/versions":
					jsonReply(http.StatusCreated, `{"workflowId":"w1","number":3}`)(w, r)
				case "GET " + workflows + "/w1/versions/2":
					jsonReply(http.StatusOK, `{"workflowId":"w1","number":2,"document":{"apiVersion":"machinarchy.io/workflow/v1"}}`)(w, r)
				case "GET " + workflows + "/w1/runs":
					jsonReply(http.StatusOK, `{"items":[{"id":"`+workflowRunID+`","workflowVersion":2,"state":"completed","hosts":1}]}`)(w, r)
				case "POST " + workflows + "/w1/runs":
					jsonReply(http.StatusCreated, workflowRunJSON(tc.state))(w, r)
				case "GET " + run, "POST " + run + "/pause", "POST " + run + "/resume", "POST " + run + "/abort",
					"POST " + run + "/approve", "POST " + run + "/reject":
					jsonReply(http.StatusOK, workflowRunJSON(tc.state))(w, r)
				case "POST /api/v1/managed/operations/preview":
					jsonReply(http.StatusOK, `{"hosts":[{"metadata":{"id":"h1","name":"web-01"}}],"targetsHash":"x"}`)(w, r)
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			})
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			var posts []string
			server.mu.Lock()
			defer server.mu.Unlock()
			for _, request := range server.requests {
				if request.Method == http.MethodPost && request.Path != "/api/v1/managed/operations/preview" {
					posts = append(posts, request.Path+" "+string(request.Body))
				}
			}
			if len(posts) != len(tc.posts) {
				t.Fatalf("posts = %q, want %q", posts, tc.posts)
			}
			for i, want := range tc.posts {
				path, part, _ := strings.Cut(want, " ")
				if !strings.HasPrefix(posts[i], path+" ") || !strings.Contains(posts[i], part) {
					t.Errorf("post = %q, want %q", posts[i], want)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
			if strings.Contains(all, "\x1b[2J") || strings.Contains(all, "\u202e") {
				t.Errorf("unsanitized output:\n%s", all)
			}
		})
	}
}
