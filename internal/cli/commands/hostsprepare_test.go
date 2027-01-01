package commands_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const (
	lookRunID    = "0a0a0a0a-1111-4111-8111-111111111111"
	prepareRunID = "0b0b0b0b-1111-4111-8111-111111111111"
	prepareInput = `"profile":"prof-2","access":{"name":"sudo-admin","user":"admin\u200b","revision":7},"look":"` + lookRunID + `","assignments":[{"id":"a1","name":"web-motd","revision":2}],"lists":[` +
		`{"hosts":["h1"],"login":{"user":"deploy","profile":"prof-1","revision":3},"service":true,"before":"executor.probe\n","beforeSha256":"aa","keep":[{"line":"executor.probe","from":"hand"},{"line":"config.apply file /etc/mo\u200btd\u202e","from":"hand"}],` +
		`"add":[{"line":"config.apply file /etc/motd","from":"assignment"},{"line":"config.apply group sudo\u001b[2J","from":"allow","root":true}],` +
		`"drop":["config.apply file /etc/old","config.apply file /etc/o\u2028ld"],"afterSha256":"bb"}]`
	heldPrepare = `{"id":"` + prepareRunID + `","spec":{"task":{"name":"executor.prepare","input":{` + prepareInput + `},"timeoutSeconds":300}},` +
		`"status":{"state":"PendingApproval","approval":{"expiresAt":"2026-12-26T12:00:00Z"},"targets":[{"spec":{"hostId":"h1","displayName":"web-01"},"state":"Pending"}]}}`
)

// prepareServer has web-01, whose look ends as target says.
func prepareServer(t *testing.T, target string) *apiServer {
	t.Helper()

	return prepareServerStoring(t, target, prepareInput)
}

// prepareServerStoring stores another input than the one it showed.
func prepareServerStoring(t *testing.T, target, stored string) *apiServer {
	t.Helper()
	web01 := hostJSON("h1", "web-01", 2, "prof-1", "Active", "True", "Ready", `{"tier":"web"}`)

	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		input := prepareInput
		if strings.HasSuffix(r.URL.Path, "/host-preparations") && !strings.Contains(string(server.last(t).Body), `"validateOnly":true`) {
			input = stored
		}
		w.Header().Set("Content-Type", "application/json")
		answer := map[string]string{
			"GET /api/v1/environments": `[{"id":2,"name":"staging","description":""}]`,
			"GET /api/v1/members":      server.members,
			"POST /api/v1/managed/operations/" + prepareRunID + "/approve": `{"id":"` + prepareRunID + `","status":{"state":"Queued","approval":{"decision":"confirmed","note":"confirmed by the only owner, who also asked for it"}}}`,
			"GET /api/v1/managed/access-profiles":                          `{"items":[{"id":"prof-1","name":"deploy","currentRevision":1},{"id":"prof-2","name":"sudo-admin","currentRevision":1}]}`,
			"GET /api/v1/managed/hosts":                                    `{"items":[` + web01 + `]}`,
			"POST /api/v1/managed/operations/preview":                      `{"hosts":[` + web01 + `],"excluded":[],"unknownIncludes":[],"unknownExcludes":[],"targetsHash":"abc"}`,
			"GET /api/v1/managed/config-assignments/web-motd/allow-list":   `{"assignmentId":"a1","name":"web-motd","revision":2,"hosts":[{"hostId":"h1","name":"web-01"}],"lines":[]}`,
			"POST /api/v1/managed/operations":                              `{"id":"` + lookRunID + `","spec":{"task":{"name":"executor.look","timeoutSeconds":60}},"status":{"state":"Queued","targets":[]}}`,
			"GET /api/v1/managed/operations/" + lookRunID: `{"id":"` + lookRunID + `","spec":{"task":{"name":"executor.look","timeoutSeconds":60}},` +
				`"status":{"state":"Succeeded","targets":[{"spec":{"hostId":"h1","displayName":"web-01"},` + target + `}]}}`,
			"POST /api/v1/managed/host-preparations":         `{` + input + `,"operation":` + heldPrepare + `}`,
			"GET /api/v1/managed/operations/" + prepareRunID: heldPrepare,
		}[r.Method+" "+r.URL.Path]
		if answer == "" {
			w.WriteHeader(http.StatusNotFound)
			answer = `{"error":"not found"}`
		}
		_, _ = w.Write([]byte(answer))
	})

	return server
}

func (s *apiServer) preparations(t *testing.T) []map[string]any {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []map[string]any
	for _, request := range s.requests {
		if strings.HasSuffix(request.Path, "/host-preparations") {
			var body map[string]any
			if err := json.Unmarshal([]byte(request.Body), &body); err != nil {
				t.Fatal(err)
			}
			out = append(out, body)
		}
	}
	return out
}

const lookedAt = `"state":"Succeeded","result":{"output":"{}"}`

// The lists are shown before anything is asked, and one yes stores one run.
func TestHostsPrepare(t *testing.T) {
	server := prepareServer(t, lookedAt)
	config := writeConfig(t, server.URL, "tok")
	args := []string{"--config", config, "hosts", "prepare", "--for", "web-motd", "--access", "sudo-admin", "--allow", "config.apply group sudo"}
	shown := []string{`access entry sudo-admin, login admin\u{200b}, revision 7`, `keep   config.apply file /etc/mo\u{200b}td\u{202e}`, `drop   config.apply file /etc/o\u{2028}ld`, `sudo\u{1b}[2J`, "web-01   prepared", "login deploy may use the root service (access entry of the host, revision 3)", "keep   executor.probe", "by hand", "add    config.apply file /etc/motd", "for the assignment",
		"with --allow, amounts to root", "drop   config.apply file /etc/old", "web-motd, revision 2", "These lines stay."}

	dry := execute(t, nil, "", append(args, "--dry-run")...)
	for _, want := range shown {
		if !strings.Contains(dry.stderr, want) {
			t.Errorf("--dry-run does not say %q:\n%s", want, dry.stderr)
		}
	}
	if dry.code != 0 || strings.Contains(dry.stderr, "\x1b[2J") {
		t.Errorf("--dry-run = %+v", dry)
	}
	if sent := server.preparations(t); len(sent) != 1 || sent[0]["validateOnly"] != true {
		t.Fatalf("--dry-run sent %v", sent)
	}
	if got := execute(t, nil, "", args...); got.code == 0 || len(server.preparations(t)) != 2 {
		t.Fatalf("without a yes: %+v", got)
	}
	got := execute(t, nil, "", append(args, "--yes")...)
	sent := server.preparations(t)
	if len(sent) != 4 || sent[3]["validateOnly"] != nil || sent[3]["lookId"] != lookRunID || sent[3]["accessProfileId"] != "prof-2" {
		t.Fatalf("sent %v", sent)
	}
	if !strings.Contains(got.stderr, "--approve") || !strings.Contains(got.stderr, "machinarchy access remove sudo-admin") || got.code == 0 {
		t.Errorf("held = %+v", got)
	}
}

// Something changed between the two questions: the run holds other lines than those
// that were confirmed, and whoever asked sees them.
func TestHostsPrepareShowsWhatWasStoredInstead(t *testing.T) {
	const line = "config.apply file /etc/other"
	args := []string{"hosts", "prepare", "--for", "web-motd", "--access", "sudo-admin", "--yes", "--quiet"}
	for name, stored := range map[string]string{"a line": strings.Replace(prepareInput, "config.apply file /etc/motd", line, 1),
		"the sudo login": strings.Replace(prepareInput, `"name":"sudo-admin","user":"admin\u200b"`, `"name":"sudo-admin","user":"`+line+`"`, 1)} {
		server := prepareServerStoring(t, lookedAt, stored)
		got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, args...)...)
		if !strings.Contains(got.stderr, "other") || !strings.Contains(got.stderr, line) || !strings.Contains(got.stderr, "not what you confirmed") ||
			!strings.Contains(got.stderr, "--cancel") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	server := prepareServer(t, lookedAt)
	if got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, args...)...); strings.Contains(got.stderr, "not what you confirmed") {
		t.Errorf("nothing changed: %+v", got)
	}
}

func TestHostsPrepareStopsWhenALookFails(t *testing.T) {
	server := prepareServer(t, `"state":"Failed","result":{"errorClass":"allow_list_unreadable","explanation":{"summary":"It cannot be read.","next":"Correct it."}}`)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "prepare", "web-01", "--access", "sudo-admin", "--yes")
	if got.code == 0 || !strings.Contains(got.stderr, "web-01   allow_list_unreadable: It cannot be read. Correct it.") || len(server.preparations(t)) != 0 {
		t.Errorf("%+v", got)
	}
}

// Whoever approves sees the same lines.
func TestApprovingAPreparationShowsItsLines(t *testing.T) {
	server := prepareServer(t, lookedAt)
	config := writeConfig(t, server.URL, "tok")
	// Also with --quiet: nobody is asked about lines that were not shown.
	for _, args := range [][]string{{"--approve", "--dry-run"}, {"--approve", "--dry-run", "--quiet"}, {"--approve", "--quiet"}, {"--reject", "--quiet"}} {
		got := execute(t, nil, "", append([]string{"--config", config, "run", prepareRunID}, args...)...)
		for _, want := range []string{`access entry sudo-admin, login admin\u{200b}, revision 7`, "login deploy may use the root service", "keep   executor.probe",
			"add    config.apply file /etc/motd", "amounts to root", "drop   config.apply file /etc/old", "Hosts (1): web-01"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%q does not say %q:\n%s", args, want, got.stderr)
			}
		}
	}
}

// What cannot work is refused before the server is asked for anything.
func TestHostsPrepareRefuses(t *testing.T) {
	server := configsServer(t)
	config := writeConfig(t, server.URL, "tok")
	for _, tc := range []struct {
		says string
		args []string
	}{
		{"for each item", []string{"web-01", "--access", "x", "--allow", "config.apply"}},
		{"for each item", []string{"web-01", "--access", "x", "--allow", "executor.probe,config.observe"}},
		{"--drop", []string{"web-01", "--access", "x", "--allow", ""}},
		{"--access is required", []string{"web-01"}},
		{"host names", []string{"--access", "x"}},
		{"-l TAGS", []string{"web-01", "-l", "tier=web", "--access", "x"}},
		{"--remove takes no lines", []string{"web-01", "--access", "x", "--remove", "--for", "web-motd"}},
		{"--remove takes no lines", []string{"web-01", "--access", "x", "--remove", "--allow", "executor.probe"}},
	} {
		got := execute(t, nil, "", append([]string{"--config", config, "hosts", "prepare"}, tc.args...)...)
		if got.code != 2 || !strings.Contains(got.stderr, tc.says) {
			t.Errorf("%q = %+v", tc.args, got)
		}
	}
	server.mu.Lock()
	defer server.mu.Unlock()
	if len(server.requests) != 0 {
		t.Errorf("%d requests were sent", len(server.requests))
	}
}

// The only owner confirms a preparation by naming what gets root (ADR-133 §5):
// --yes is not enough, and it is never called an approval.
func TestTheOnlyOwnerNamesWhatGetsRoot(t *testing.T) {
	server := prepareServer(t, lookedAt)
	server.members = `[{"userId":1,"username":"maria","role":"owner"}]`
	config := writeConfig(t, server.URL, "tok")
	approve := []string{"--config", config, "run", prepareRunID, "--approve"}
	approvals := func() (n int) {
		server.mu.Lock()
		defer server.mu.Unlock()
		for _, request := range server.requests {
			if strings.HasSuffix(request.Path, "/approve") {
				n++
			}
		}
		return n
	}
	for _, extra := range [][]string{{"--yes"}, {"--confirm", "web-02"}} {
		got := execute(t, nil, "", append(approve, extra...)...)
		if got.code == 0 || approvals() != 0 || !strings.Contains(got.stderr, "web-01") {
			t.Errorf("%q = %+v", extra, got)
		}
	}
	got := execute(t, nil, "", append(approve, "--confirm", "web-01")...)
	if got.code != 0 || approvals() != 1 || !strings.Contains(got.stderr, "confirmed by the only owner") || strings.Contains(got.stderr, "Approved") {
		t.Errorf("confirming = %+v", got)
	}

	asked := execute(t, nil, "", "--config", config, "hosts", "prepare", "web-01", "--access", "sudo-admin", "--yes")
	if !strings.Contains(asked.stderr, "You are the only owner") || strings.Contains(asked.stderr, "needs a second one") {
		t.Errorf("asking = %+v", asked)
	}
}

// --for takes the hosts of the assignment that can be prepared: one with the
// agent gets the lines to add by hand.
func TestHostsPrepareForLeavesOutAgentHosts(t *testing.T) {
	inner := prepareServer(t, lookedAt)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/managed/config-assignments/web-motd/allow-list" {
			jsonReply(http.StatusOK, `{"assignmentId":"a1","name":"web-motd","revision":2,"lines":["config.apply file /etc/motd"],`+
				`"hosts":[{"hostId":"h1","name":"web-01"},{"hostId":"h9","name":"web-09","agent":true}]}`)(w, r)
			return
		}
		inner.Config.Handler.ServeHTTP(w, r)
	})
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "prepare", "--for", "web-motd", "--access", "sudo-admin", "--dry-run")
	for _, want := range []string{"web-09 has the agent", "config.apply file /etc/motd", "/etc/machinarchy/executor/allow"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("does not say %q:\n%s", want, got.stderr)
		}
	}
	if got.code != 0 {
		t.Fatalf("%+v", got)
	}
	for _, request := range server.requests {
		if strings.HasSuffix(request.Path, "/operations") && strings.Contains(string(request.Body), "h9") {
			t.Errorf("looks at the agent host: %s", request.Body)
		}
	}
}

// When the members cannot be read, it is not known whether whoever approves is
// the only owner, so the name is asked and --yes is not enough (ADR-133 §5).
func TestApprovingAPreparationWithoutTheMembersAsksTheName(t *testing.T) {
	inner := prepareServer(t, lookedAt)
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/members" {
			jsonReply(http.StatusTooManyRequests, `{"error":"rate limit exceeded","code":"rate_limited"}`)(w, r)
			return
		}
		inner.Config.Handler.ServeHTTP(w, r)
	})
	config := writeConfig(t, server.URL, "tok")
	approve := []string{"--config", config, "run", prepareRunID, "--approve"}
	approvals := func() (n int) {
		server.mu.Lock()
		defer server.mu.Unlock()
		for _, request := range server.requests {
			if strings.HasSuffix(request.Path, "/approve") {
				n++
			}
		}
		return n
	}
	got := execute(t, nil, "", append(approve, "--yes")...)
	if got.code == 0 || approvals() != 0 || !strings.Contains(got.stderr, "--confirm web-01") {
		t.Fatalf("--yes = %+v, approvals %d", got, approvals())
	}
	got = execute(t, nil, "", append(approve, "--confirm", "web-01")...)
	if got.code != 0 || approvals() != 1 {
		t.Errorf("named = %+v, approvals %d", got, approvals())
	}
	// A rejection gives nothing, so it asks no name.
	got = execute(t, nil, "", "--config", config, "run", prepareRunID, "--reject", "--yes")
	if strings.Contains(got.stderr, "--confirm") {
		t.Errorf("reject = %+v", got)
	}
}
