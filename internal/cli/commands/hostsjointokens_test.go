package commands_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// sentJoinTokens are the bodies of the requests that made a token.
func sentJoinTokens(server *apiServer) []map[string]any {
	server.mu.Lock()
	defer server.mu.Unlock()
	var sent []map[string]any
	for _, request := range server.requests {
		if request.Method == http.MethodPost && request.Path == "/api/v1/agents/join-tokens" {
			var body map[string]any
			_ = json.Unmarshal(request.Body, &body)
			sent = append(sent, body)
		}
	}

	return sent
}

// joinTokenServer serves the routes of `hosts join-tokens`.
func joinTokenServer(t *testing.T, deleted *[]string) *apiServer {
	t.Helper()
	write := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			write(w, 200, `[{"id":1,"name":"default"},{"id":2,"name":"prod","protected":true}]`)
		case "GET /api/v1/managed/access-profiles":
			write(w, 200, `{"items":[{"id":"prof-1","name":"deploy","currentRevision":1},{"id":"prof-2","name":"agents","currentRevision":1}]}`)
		case "POST /api/v1/agents/join-tokens":
			var body struct {
				AccessProfileID string `json:"accessProfileId"`
			}
			if _ = json.NewDecoder(r.Body).Decode(&body); body.AccessProfileID == "prof-2" {
				write(w, 201, `{"id":"join-2","name":"web","environmentId":1,"labels":{},"accessProfileId":"prof-2","connectorKind":"agent","maxHosts":3,"hosts":0,
					"expiresAt":"2099-01-01T00:00:00Z","token":"maj_SECRET","username":"","publicKey":"","reaches":[]}`)
				return
			}
			write(w, 201, `{"id":"join-1","name":"web","environmentId":1,"labels":{"tier":"web"},"accessProfileId":"prof-1","maxHosts":20,"hosts":0,
				"expiresAt":"2099-01-01T00:00:00Z","token":"maj_SECRET","username":"deploy","publicKey":"ssh-ed25519 AAAAKEY it's a comment",
				"reaches":[{"kind":"assignment","name":"motd","hosts":3,"maxTargets":10},{"kind":"schedule","name":"nightly","hosts":0,"maxTargets":50}]}`)
		case "GET /api/v1/agents/join-tokens":
			write(w, 200, `{"items":[
				{"id":"join-2","name":"web","environmentId":1,"labels":{"tier":"web"},"accessProfileId":"prof-1","maxHosts":20,"hosts":3,"expiresAt":"2099-01-01T00:00:00Z"},
				{"id":"join-1","name":"db","environmentId":2,"labels":{},"accessProfileId":"prof-1","maxHosts":2,"hosts":2,"refused":4,"expiresAt":"2099-01-01T00:00:00Z","warnings":["full","refused"]},
				{"id":"join-0","name":"old","environmentId":1,"labels":{},"accessProfileId":"gone","maxHosts":2,"hosts":0,"expiresAt":"2020-01-01T00:00:00Z","revokedAt":"2020-01-01T00:00:00Z"}]}`)
		case "DELETE /api/v1/agents/join-tokens/join-2":
			*deleted = append(*deleted, "join-2")
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, 404, `{"error":"no route","code":"not_found"}`)
		}
	})
}

func TestHostsJoinTokensCreatePrintsTheStartScript(t *testing.T) {
	server := joinTokenServer(t, new([]string))
	got := agentRun(t, server, false, "", "hosts", "join-tokens", "create", "web", "--access", "deploy", "--max", "20",
		"--tag", "tier=web", "--expires", "7d", "--forget-after", "7d", "--url", "https://machinarchy.example.com/", "--no-input")
	if got.code != 0 {
		t.Fatalf("create = %+v", got)
	}
	sent := sentJoinTokens(server)
	if len(sent) != 1 || sent[0]["accessProfileId"] != "prof-1" || sent[0]["maxHosts"] != float64(20) || sent[0]["ttlSeconds"] != float64(7*24*3600) || sent[0]["forgetAfterSeconds"] != float64(7*24*3600) ||
		sent[0]["labels"].(map[string]any)["tier"] != "web" {
		t.Errorf("sent = %v", sent)
	}
	// Only the script is on standard output, so that > join.sh holds it.
	for _, want := range []string{"#!/bin/sh\n", "url='https://machinarchy.example.com'\n", "token='maj_SECRET'\n", "login='deploy'\n",
		`key='ssh-ed25519 AAAAKEY it'\''s a comment'` + "\n"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("the script lacks %q:\n%s", want, got.stdout)
		}
	}
	if !strings.HasPrefix(got.stdout, "#!/bin/sh\n") || strings.Contains(got.stderr, "maj_SECRET") {
		t.Errorf("stdout or stderr is wrong:\n%s\n%s", got.stdout, got.stderr)
	}
	for _, want := range []string{"assignment motd", "3 of 10", "schedule nightly", "allows 10"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q:\n%s", want, got.stderr)
		}
	}
	// Only the assignment can be pushed past its limit.
	if strings.Count(got.stderr, "Warning:") != 1 {
		t.Errorf("warnings:\n%s", got.stderr)
	}
}

// With an entry for agents the token alone is printed, never a start script
// that would make an SSH login without a name.
func TestHostsJoinTokensCreateForAgentsPrintsTheToken(t *testing.T) {
	server := joinTokenServer(t, new([]string))
	got := agentRun(t, server, false, "", "hosts", "join-tokens", "create", "web", "--access", "agents", "--max", "3", "--no-input")
	if got.code != 0 || got.stdout != "maj_SECRET\n" {
		t.Fatalf("create = %+v", got)
	}
	if strings.Contains(got.stderr, "maj_SECRET") || !strings.Contains(got.stderr, "MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE") || strings.Contains(got.stderr, "script") {
		t.Errorf("stderr = %s", got.stderr)
	}
	got = agentRun(t, server, false, "", "hosts", "join-tokens", "create", "web", "--access", "agents", "--max", "3", "--no-input", "-o", "json")
	if got.code != 0 || !strings.Contains(got.stdout, `"maj_SECRET"`) || strings.Contains(got.stdout, `"script"`) {
		t.Errorf("json = %+v", got)
	}
}

func TestHostsJoinTokensCreateChecksItsInput(t *testing.T) {
	server := joinTokenServer(t, new([]string))
	base := []string{"hosts", "join-tokens", "create", "web", "--no-input"}
	for says, args := range map[string][]string{
		"--access":       {"--max", "1"},
		"--max":          {"--access", "deploy"},
		"--expires":      {"--access", "deploy", "--max", "1", "--expires", "soon"},
		"--confirm-env":  {"--access", "deploy", "--max", "1", "--env", "prod"},
		"--forget-after": {"--access", "deploy", "--max", "1", "--forget-after", "30m"},
		"--url":          {"--access", "deploy", "--max", "1", "--url", "ftp://x"},
		"KEY=VALUE":      {"--access", "deploy", "--max", "1", "--tag", "web"},
	} {
		got := agentRun(t, server, false, "", append(append([]string{}, base...), args...)...)
		if got.code == 0 || !strings.Contains(got.stderr, says) {
			t.Errorf("%v = %d %q, want a failure that names %s", args, got.code, got.stderr, says)
		}
	}
	if sent := sentJoinTokens(server); len(sent) != 0 {
		t.Fatalf("something was sent: %v", sent)
	}
	got := agentRun(t, server, false, "", append(base, "--access", "deploy", "--max", "1", "--env", "prod", "--confirm-env", "prod")...)
	sent := sentJoinTokens(server)
	if got.code != 0 || len(sent) != 1 || sent[0]["environmentId"] != float64(2) {
		t.Fatalf("confirmed create = %+v, sent %v", got, sent)
	}
	// A server cannot reach this computer's Machinarchy by these names.
	if !strings.Contains(got.stderr, "--url") {
		t.Errorf("stderr does not say that the address is local: %s", got.stderr)
	}
}

func TestHostsJoinTokensListAndRevoke(t *testing.T) {
	var deleted []string
	server := joinTokenServer(t, &deleted)
	got := agentRun(t, server, false, "", "hosts", "join-tokens")
	if got.code != 0 {
		t.Fatalf("list = %+v", got)
	}
	for _, want := range []string{"web", "3 of 20", "tier=web", "prod", "full, refused 4", "revoked", "deploy"} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("list lacks %q:\n%s", want, got.stdout)
		}
	}
	if got = agentRun(t, server, false, "", "hosts", "join-tokens", "revoke", "web", "--no-input"); got.code == 0 {
		t.Errorf("revoke without a confirmation = %+v", got)
	}
	got = agentRun(t, server, false, "", "hosts", "join-tokens", "revoke", "web", "--confirm", "web", "--no-input")
	if got.code != 0 || len(deleted) != 1 {
		t.Fatalf("revoke = %+v, deleted %v", got, deleted)
	}
	if got = agentRun(t, server, false, "", "hosts", "join-tokens", "revoke", "old", "--confirm", "old", "--no-input"); got.code == 0 {
		t.Errorf("a revoked token was revoked again: %+v", got)
	}
}
