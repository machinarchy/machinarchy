package commands_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// A workflow start is named, never sent twice by itself, and when no answer came
// the CLI says how to send it again without starting a second run.
func TestWorkflowsStartIdempotencyKey(t *testing.T) {
	const workflows = "/api/v1/managed/workflows"
	start := func(t *testing.T, answer http.HandlerFunc, flags ...string) (result, []string) {
		t.Helper()
		base := configsServer(t)
		var mu sync.Mutex
		var keys []string
		server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.Method + " " + r.URL.Path {
			case "GET " + workflows + "/maintain":
				jsonReply(http.StatusOK, `{"id":"w1","name":"maintain","latestVersion":2}`)(w, r)
			case "POST " + workflows + "/w1/runs":
				mu.Lock()
				keys = append(keys, r.Header.Get("Idempotency-Key"))
				mu.Unlock()
				answer(w, r)
			case "POST /api/v1/managed/operations/preview":
				jsonReply(http.StatusOK, `{"hosts":[{"metadata":{"id":"h1","name":"web-01"}}],"targetsHash":"x"}`)(w, r)
			default:
				base.Config.Handler.ServeHTTP(w, r)
			}
		})
		got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok"), "workflows", "start", "maintain",
			"--on", "web-01", "--batch-size", "1", "--yes", "--confirm-env", "production"}, flags...)...)
		mu.Lock()
		defer mu.Unlock()
		return got, keys
	}
	echo := func(w http.ResponseWriter, r *http.Request) {
		body := strings.Replace(workflowRunJSON("running"), "{", `{"idempotencyKey":"`+r.Header.Get("Idempotency-Key")+`",`, 1)
		jsonReply(http.StatusCreated, body)(w, r)
	}

	got, keys := start(t, echo, "--idempotency-key", "maintain-1")
	if got.code != 0 || len(keys) != 1 || keys[0] != "maintain-1" || strings.Contains(got.stderr, "ignored") {
		t.Fatalf("a key that was given = %q, %+v", keys, got)
	}
	if got, keys = start(t, echo); got.code != 0 || len(keys) != 1 || keys[0] == "" {
		t.Fatalf("no key given = %q, %+v", keys, got)
	}

	for name, answer := range map[string]http.HandlerFunc{
		"dropped":       func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) },
		"broke midway":  jsonReply(http.StatusInternalServerError, `{"error":"request failed","code":"internal"}`),
		"proxy timeout": jsonReply(http.StatusGatewayTimeout, `{}`),
	} {
		got, keys := start(t, answer)
		if got.code != clierr.ExitUnavailable || len(keys) != 1 || keys[0] == "" {
			t.Fatalf("%s = %q, %+v", name, keys, got)
		}
		for _, want := range []string{"may or may not have", "machinarchy workflows runs maintain", "--idempotency-key " + keys[0], "--version 2"} {
			if !strings.Contains(got.stderr, want) {
				t.Errorf("%s: stderr lacks %q:\n%s", name, want, got.stderr)
			}
		}
	}

	old := jsonReply(http.StatusCreated, workflowRunJSON("running"))
	if got, _ := start(t, old, "--idempotency-key", "maintain-1"); got.code != 0 || !strings.Contains(got.stderr, "the server ignored --idempotency-key") {
		t.Fatalf("a server without keys = %+v", got)
	}
	reused := jsonReply(http.StatusConflict, `{"error":"used","code":"idempotency_key_reused"}`)
	if got, _ := start(t, reused, "--idempotency-key", "maintain-1"); got.code != clierr.ExitConflict || !strings.Contains(got.stderr, "Nothing ran") {
		t.Fatalf("a reused key = %+v", got)
	}
	for _, bad := range []string{"", "a b", strings.Repeat("k", 129)} {
		if got, keys := start(t, echo, "--idempotency-key", bad); got.code != clierr.ExitUsage || len(keys) != 0 {
			t.Errorf("key %q = %q, %+v", bad, keys, got)
		}
	}
}
