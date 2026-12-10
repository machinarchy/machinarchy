package commands_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func TestHostRelationshipCommands(t *testing.T) {
	const relationship = `{"id":"r1","from":{"hostId":"h1","service":"shop.service"},"to":{"hostId":"h2"},"createdAt":"2026-12-10T10:00:00Z"}`
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/host-relationships":
			_, _ = w.Write([]byte(`{"items":[` + relationship + `]}`))
		case "GET /api/v1/managed/hosts":
			// A host name that tries to drive the terminal.
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"id":"h1","name":"web\u001b[31m-1"}},{"metadata":{"id":"h2","name":"db-1"}}]}`))
		case "POST /api/v1/managed/host-relationships":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(relationship))
		case "DELETE /api/v1/managed/host-relationships/r1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) result {
		t.Helper()

		return execute(t, nil, "", append([]string{"--config", config, "hosts", "relationships"}, args...)...)
	}
	deleted := func() bool {
		server.mu.Lock()
		defer server.mu.Unlock()

		return slices.ContainsFunc(server.requests, func(r apiRequest) bool { return r.Method == http.MethodDelete })
	}

	if got := run(); got.code != 0 || !strings.Contains(got.stdout, "(shop.service)") || !strings.Contains(got.stdout, "db-1") || strings.Contains(got.stdout, "\x1b") {
		t.Fatalf("list = %+v", got)
	}
	if got := run("-q"); got.code != 0 || got.stdout != "r1\n" {
		t.Fatalf("-q = %+v", got)
	}

	if got := run("create", "web-1", "db-1", "--service", "shop.service"); got.code != 0 {
		t.Fatalf("create = %+v", got)
	}
	server.mu.Lock()
	body := strings.TrimSpace(string(server.requests[len(server.requests)-1].Body))
	server.mu.Unlock()
	if body != `{"from":{"host":"web-1","service":"shop.service"},"to":{"host":"db-1"}}` {
		t.Fatalf("create sent %s", body)
	}
	if got := run("create", "web-1", "db-1", "--on-service", ""); got.code != 2 {
		t.Fatalf("empty service = %+v", got)
	}

	if got := run("delete", "r1"); got.code == 0 || deleted() {
		t.Fatalf("delete without a yes = %+v", got)
	}
	if got := run("delete", "r1", "--yes"); got.code != 0 || !deleted() {
		t.Fatalf("delete = %+v", got)
	}
}
