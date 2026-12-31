package commands_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
)

const (
	observeLine = "config.observe file /etc/motd"
	applyLine   = "config.apply file /etc/motd"
	linesOfWeb  = `[{"line":"` + observeLine + `","from":"assignment"},{"line":"` + applyLine + `","from":"assignment"}]`
	anInstaller = "http://127.0.0.1:1/install/agent.sh"
)

func permissionsJSON(hosts string) string {
	return `{"assignments":[{"id":"a1","name":"web-motd","revision":2}],"hosts":[` + hosts + `]}`
}

// linesServer is installServer with an assignment and the lines it needs.
func linesServer(t *testing.T, installURL string, status int, permissions string) *apiServer {
	t.Helper()
	inner := installServer(t, "mae_"+strings.Repeat("A", 43), installURL)
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/config-assignments/web-motd/allow-list":
			jsonReply(http.StatusOK, `{"assignmentId":"a1","name":"web-motd","revision":2,"hosts":[],"lines":[]}`)(w, r)
		case "POST /api/v1/managed/host-permissions":
			jsonReply(status, permissions)(w, r)
		default:
			inner.Config.Handler.ServeHTTP(w, r)
		}
	})
}

func (s *apiServer) bodies(t *testing.T, path string) []map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, request := range s.requests {
		if request.Path == path && request.Method == http.MethodPost {
			var body map[string]any
			if err := json.Unmarshal([]byte(request.Body), &body); err != nil {
				t.Fatal(err)
			}
			out = append(out, body)
		}
	}
	return out
}

// ADR-137 §4: the lines stand readable behind the token, one below the other.
func TestHostsAddAgentForAnAssignment(t *testing.T) {
	server := linesServer(t, anInstaller, http.StatusOK, permissionsJSON(`{"hostId":"h7","name":"web-01","lines":`+
		strings.TrimSuffix(linesOfWeb, "]")+`,{"line":"config.apply group sudo","from":"assignment","root":true}]}`))
	got := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--for", "web-motd", "--no-input")
	want := "sudo bash agent.sh mae_" + strings.Repeat("A", 43) + " \\\n  --allow '" + observeLine + "' \\\n  --allow '" + applyLine + "' \\\n  --allow 'config.apply group sudo')\n"
	if got.code != 0 || !strings.HasSuffix(got.stdout, want) {
		t.Fatalf("%+v\nwant the end %q", got, want)
	}
	if !strings.Contains(got.stderr, "amount to root:\n  config.apply group sudo") {
		t.Errorf("does not mark what amounts to root: %s", got.stderr)
	}
	sent := server.bodies(t, "/api/v1/managed/host-permissions")
	if len(sent) != 1 || sent[0]["validateOnly"] != nil || !slices.Equal(sent[0]["hostIds"].([]any), []any{"h7"}) || !slices.Equal(sent[0]["assignments"].([]any), []any{"web-motd"}) {
		t.Errorf("asked %v", sent)
	}
	document := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--for", "web-motd", "--no-input", "-o", "json")
	if document.code != 0 || !strings.Contains(document.stdout, `--allow '`+applyLine+`'`) || !strings.Contains(document.stdout, `"allow": [`) {
		t.Errorf("json: %+v", document)
	}
}

func TestHostsAddAgentForRefuses(t *testing.T) {
	fine := permissionsJSON(`{"hostId":"h7","name":"web-01","lines":` + linesOfWeb + `}`)
	const hosts, tokens = "/api/v1/managed/hosts", "/api/v1/agents/enrollment-tokens"
	for name, tc := range map[string]struct {
		url     string
		status  int
		lines   string
		args    []string
		says    string
		created int
	}{
		"an unknown assignment": {url: anInstaller, status: 200, lines: fine, args: []string{"--for", "nothing"}, says: "nothing"},
		"with --token-out":      {url: anInstaller, status: 200, lines: fine, args: []string{"--for", "web-motd", "--token-out", "x"}, says: "--token-out"},
		"with --agent-url":      {url: anInstaller, status: 200, lines: fine, args: []string{"--for", "web-motd", "--agent-url", "https://a.example.com"}, says: "--agent-url"},
		"no installer":          {status: 200, lines: fine, args: []string{"--for", "web-motd"}, says: "no installer"},
		"no match":              {url: anInstaller, status: 400, lines: `{"error":"assignment web-motd matches none of these hosts"}`, args: []string{"--for", "web-motd"}, says: "machinarchy hosts prepare web-01 --for web-motd", created: 1},
		"another host's lines":  {url: anInstaller, status: 200, lines: permissionsJSON(`{"hostId":"h1","name":"x","lines":` + linesOfWeb + `}`), args: []string{"--for", "web-motd"}, says: "no lines", created: 1},
		"exec.run":              {url: anInstaller, status: 200, lines: permissionsJSON(`{"hostId":"h7","name":"x","lines":[{"line":"exec.run"}]}`), args: []string{"--for", "web-motd"}, says: "no command is made of", created: 1},
		"a folder":              {url: anInstaller, status: 200, lines: permissionsJSON(`{"hostId":"h7","name":"x","lines":[{"line":"config.apply file /etc/"}]}`), args: []string{"--for", "web-motd"}, says: "no command is made of", created: 1},
		"a line with two":       {url: anInstaller, status: 200, lines: permissionsJSON(`{"hostId":"h7","name":"x","lines":[{"line":"config.apply file /a\nexec.run"}]}`), args: []string{"--for", "web-motd"}, says: "no command is made of", created: 1},
		"what cannot be seen":   {url: anInstaller, status: 200, lines: permissionsJSON(`{"hostId":"h7","name":"x","lines":[{"line":"config.apply file /a\u202eb"}]}`), args: []string{"--for", "web-motd"}, says: "no command is made of", created: 1},
	} {
		server := linesServer(t, tc.url, tc.status, tc.lines)
		if tc.url == "" {
			server = agentServer(t, false, true)
		}
		got := agentRun(t, server, false, "", append([]string{"hosts", "add", "web-01", "--agent", "--no-input"}, tc.args...)...)
		if got.code == 0 || got.stdout != "" || !strings.Contains(got.stderr, tc.says) || server.countOf("POST", hosts) != tc.created || server.countOf("POST", tokens) != 0 {
			t.Errorf("%s: hosts %d, tokens %d, %+v", name, server.countOf("POST", hosts), server.countOf("POST", tokens), got)
		}
	}
	server := linesServer(t, anInstaller, http.StatusOK, fine)
	if got := agentRun(t, server, false, "", "hosts", "add", "web-01", "10.0.0.5", "--for", "web-motd", "--no-input"); got.code != 2 || !strings.Contains(got.stderr, "--for goes with --agent") {
		t.Errorf("over SSH: %+v", got)
	}
}

// prepareAgentServer has web-01 over SSH and web-08 and web-09 with the agent.
func prepareAgentServer(t *testing.T, withSSH, installer bool) *apiServer {
	t.Helper()
	inner := prepareServer(t, lookedAt)
	host := func(id, name string) string {
		return hostJSON(id, name, 2, "prof-9", "Active", "True", "Ready", `{"tier":"web"}`)
	}
	ssh := ""
	if withSSH {
		ssh = `{"hostId":"h1","name":"web-01"},`
	}
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/config-assignments/web-motd/allow-list":
			jsonReply(http.StatusOK, `{"assignmentId":"a1","name":"web-motd","revision":2,"lines":["`+applyLine+`"],"hosts":[`+ssh+
				`{"hostId":"h8","name":"web-08","agent":true},{"hostId":"h9","name":"web-09","agent":true}]}`)(w, r)
		case "GET /api/v1/agents/controller-key":
			extra := ""
			if installer {
				extra = `,"installUrl":"` + anInstaller + `","installSha256":"` + strings.Repeat("a", 64) + `"`
			}
			jsonReply(http.StatusOK, `{"publicKeys":["KEY1"]`+extra+`}`)(w, r)
		case "POST /api/v1/managed/host-permissions":
			var asked []string
			for _, id := range []string{"h8", "h9"} {
				if strings.Contains(string(server.last(t).Body), id) {
					asked = append(asked, `{"hostId":"`+id+`","name":"web-0`+id[1:]+`","lines":`+linesOfWeb+`}`)
				}
			}
			jsonReply(http.StatusOK, permissionsJSON(strings.Join(asked, ",")))(w, r)
		case "POST /api/v1/managed/operations/preview":
			var hosts []string
			body := string(server.last(t).Body)
			for id, name := range map[string]string{"h1": "web-01", "h8": "web-08", "h9": "web-09", "h5": "web-05"} {
				if strings.Contains(body, `"`+id+`"`) || strings.Contains(body, `"`+name+`"`) {
					hosts = append(hosts, host(id, name))
				}
			}
			jsonReply(http.StatusOK, `{"hosts":[`+strings.Join(hosts, ",")+`],"excluded":[],"unknownIncludes":[],"unknownExcludes":[],"targetsHash":"abc"}`)(w, r)
		default:
			inner.Config.Handler.ServeHTTP(w, r)
		}
	})
	return server
}

const pasteForWeb = "sudo bash agent.sh \\\n  --allow '" + observeLine + "' \\\n  --allow '" + applyLine + "')\n"

// ADR-135 §5: a host with the agent gets a command with the lines only, without
// a token, --access or an approval.
func TestHostsPrepareForAHostWithTheAgent(t *testing.T) {
	server := prepareAgentServer(t, false, true)
	config := writeConfig(t, server.URL, "tok")
	got := execute(t, nil, "", "--config", config, "hosts", "prepare", "web-09", "--for", "web-motd")
	if got.code != 0 || !strings.HasSuffix(got.stdout, pasteForWeb) || strings.Contains(got.stdout, "mae_") || !strings.Contains(got.stderr, "on web-09 run") {
		t.Fatalf("%+v", got)
	}
	// Hosts with the same lines share one command.
	both := execute(t, nil, "", "--config", config, "hosts", "prepare", "--for", "web-motd", "--allow", "executor.probe")
	if both.code != 0 || strings.Count(both.stdout, "sudo bash") != 1 || !strings.Contains(both.stderr, "web-08, web-09") {
		t.Fatalf("%+v", both)
	}
	sent := server.bodies(t, "/api/v1/managed/host-permissions")
	if len(sent) != 2 || !slices.Equal(sent[0]["hostIds"].([]any), []any{"h9"}) || !slices.Equal(sent[1]["hostIds"].([]any), []any{"h8", "h9"}) ||
		!slices.Equal(sent[1]["allow"].([]any), []any{"executor.probe"}) || sent[0]["validateOnly"] != nil {
		t.Fatalf("asked %v", sent)
	}
	dry := execute(t, nil, "", "--config", config, "hosts", "prepare", "web-09", "--for", "web-motd", "--dry-run")
	if dry.code != 0 || dry.stdout != "" || !strings.Contains(dry.stderr, applyLine) || server.bodies(t, "/api/v1/managed/host-permissions")[2]["validateOnly"] != true {
		t.Fatalf("--dry-run: %+v", dry)
	}
	document := execute(t, nil, "", "--config", config, "hosts", "prepare", "web-09", "--for", "web-motd", "-o", "json")
	if document.code != 0 || !strings.Contains(document.stdout, `"installCommand": "(d=$(mktemp -d)`) || !strings.Contains(document.stdout, `"web-09"`) {
		t.Fatalf("json: %+v", document)
	}
	if server.countOf("POST", "/api/v1/managed/operations") != 0 || server.countOf("POST", "/api/v1/agents/enrollment-tokens") != 0 {
		t.Error("a look ran or a token was made")
	}
	for name, args := range map[string][]string{"no match": {"web-05", "--for", "web-motd"}, "lines back": {"web-09", "--for", "web-motd", "--drop-unused"},
		"without --for": {"web-09"}} {
		before := len(server.bodies(t, "/api/v1/managed/host-permissions"))
		got := execute(t, nil, "", append([]string{"--config", config, "hosts", "prepare"}, args...)...)
		if got.code == 0 || got.stdout != "" || len(server.bodies(t, "/api/v1/managed/host-permissions")) != before {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Beside a run for the hosts over SSH nothing but that run's own output goes to
// standard output, and only its hosts are looked at.
func TestHostsPrepareForBothKindsOfHosts(t *testing.T) {
	server := prepareAgentServer(t, true, true)
	config := writeConfig(t, server.URL, "tok")
	if got := execute(t, nil, "", "--config", config, "hosts", "prepare", "--for", "web-motd"); got.code != 2 || !strings.Contains(got.stderr, "--access is required") ||
		len(server.bodies(t, "/api/v1/managed/host-permissions")) != 0 {
		t.Fatalf("without --access: %+v", got)
	}
	got := execute(t, nil, "", "--config", config, "hosts", "prepare", "--for", "web-motd", "--access", "sudo-admin", "--yes")
	if strings.Contains(got.stdout, "agent.sh") || !strings.Contains(got.stderr, pasteForWeb) || !strings.Contains(got.stderr, "--approve") {
		t.Fatalf("%+v", got)
	}
	looks := server.bodies(t, "/api/v1/managed/operations")
	if len(looks) != 1 || strings.Contains(strings.Join(strings.Fields(mustJSON(t, looks[0])), ""), "h9") {
		t.Fatalf("looked at %v", looks)
	}
}

// A server that hands out no installer: the lines are added by hand, as before.
func TestHostsPrepareForAgentHostsOfAnOlderServer(t *testing.T) {
	server := prepareAgentServer(t, false, false)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "prepare", "web-09", "--for", "web-motd")
	for _, want := range []string{"web-09 has the agent", "  " + applyLine, "/etc/machinarchy/executor/allow", "by hand"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("does not say %q: %s", want, got.stderr)
		}
	}
	if got.code == 0 || got.stdout != "" || strings.Contains(got.stderr, "web-08") || len(server.bodies(t, "/api/v1/managed/host-permissions")) != 0 {
		t.Errorf("%+v", got)
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
