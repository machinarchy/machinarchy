package commands_test

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

func groupJSON(id, name, selector, includes string) string {
	return `{"id":"` + id + `","name":"` + name + `","selector":"` + selector + `","includes":` + includes +
		`,"revision":3,"createdAt":"2026-12-01T10:00:00Z","updatedAt":"2026-12-01T10:00:00Z"}`
}

// groupsServer is a managed API with one group whose description tries to
// drive the terminal.
func groupsServer(t *testing.T) *apiServer {
	t.Helper()
	web := strings.Replace(groupJSON("g1", "web", "tier=web", `["g2"]`), `"revision"`, `"description":"pub\u001b[31mlic","revision"`, 1)

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/groups":
			_, _ = w.Write([]byte(`{"items":[` + web + "," + groupJSON("g2", "lb", "tier=lb", "[]") + `]}`))
		case "GET /api/v1/managed/groups/web", "PUT /api/v1/managed/groups/g1":
			_, _ = w.Write([]byte(web))
		case "POST /api/v1/managed/groups":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(web))
		case "DELETE /api/v1/managed/groups/g1":
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
}

func TestHostGroupCommands(t *testing.T) {
	server := groupsServer(t)
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) result {
		t.Helper()

		return execute(t, nil, "", append([]string{"--config", config, "hosts", "groups"}, args...)...)
	}
	// sent is the body of the last request with this method.
	sent := func(method string) string {
		server.mu.Lock()
		defer server.mu.Unlock()
		for i := len(server.requests) - 1; i >= 0; i-- {
			if server.requests[i].Method == method {
				return strings.TrimSpace(string(server.requests[i].Body))
			}
		}

		return ""
	}

	for _, args := range [][]string{nil, {"show", "web"}} {
		got := run(args...)
		if got.code != 0 || !strings.Contains(got.stdout, "web") || !strings.Contains(got.stdout, "lb") || strings.Contains(got.stdout, "\x1b") {
			t.Fatalf("%v = %+v", args, got)
		}
	}
	if got := run("-q"); got.code != 0 || got.stdout != "lb\nweb\n" {
		t.Fatalf("-q = %+v", got)
	}

	if got := run("create", "web", "--tagged", "tier=web", "--include", "lb"); got.code != 0 ||
		sent(http.MethodPost) != `{"name":"web","selector":"tier=web","includes":["lb"]}` {
		t.Fatalf("create = %+v, sent %s", got, sent(http.MethodPost))
	}

	// An update keeps what it does not name and carries the revision read.
	if got := run("update", "web", "--no-include", "-o", "json"); got.code != 0 || !strings.Contains(got.stdout, `"name"`) {
		t.Fatalf("update = %+v", got)
	}
	if body := sent(http.MethodPut); body != "{\"expectedRevision\":3,\"description\":\"pub\\u001b[31mlic\",\"selector\":\"tier=web\"}" {
		t.Fatalf("update sent %s", body)
	}

	if got := run("delete", "web"); got.code == 0 || sent(http.MethodDelete) != "" || slices.ContainsFunc(server.requests, func(r apiRequest) bool { return r.Method == http.MethodDelete }) {
		t.Fatalf("delete without a yes = %+v", got)
	}
	if got := run("delete", "web", "--yes", "-o", "yaml"); got.code != 0 || !strings.Contains(got.stdout, "name: web") {
		t.Fatalf("delete = %+v", got)
	}
	if got := run("show", "nope"); got.code != 6 || !strings.Contains(got.stderr, "no group") {
		t.Fatalf("unknown = %+v", got)
	}

	for _, args := range [][]string{
		{"create", "x"}, {"create", "x", "--tagged", ""}, {"create", "x", "--include", ""},
		{"update", "web"}, {"update", "web", "--tagged", "a=b", "--no-tags"}, {"show", ".."},
	} {
		if got := run(args...); got.code != 2 {
			t.Errorf("%v = %+v", args, got)
		}
	}
}

// A server that predates groups ignores ?group= and would list every host, so
// the group is read first.
func TestHostListByGroup(t *testing.T) {
	old := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/environments":
			_, _ = w.Write([]byte(`[]`))
		case "/api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + hostJSON("h1", "web-01", 1, "p", "Active", "True", "Ready", `{}`) + `]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
	got := execute(t, nil, "", "--config", writeConfig(t, old.URL, "tok"), "hosts", "--group", "web", "-o", "json")
	if got.code != 6 || strings.Contains(got.stdout, "web-01") {
		t.Fatalf("old server = %+v", got)
	}
	for _, request := range old.requests {
		if request.Path == "/api/v1/managed/hosts" {
			t.Fatalf("listed hosts without the group: %+v", old.requests)
		}
	}

	server := hostsGroupServer(t)
	got = execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "--group", "front")
	if got.code != 0 {
		t.Fatalf("list = %+v", got)
	}
}

func TestRunOnGroup(t *testing.T) {
	newFake := func() *runFake {
		fake := newRunFake(append(fleet("web", 2, 1), fleet("db", 1, 2)...)...)
		fake.groups = map[string]string{"web": "tier=web", "db": "tier=db"}

		return fake
	}

	fake := newFake()
	got := runCLI(t, fake, runCfg{}, "run", "--group", "web", "--group", "db", "--env", "production", "--yes", "--detach", "--", "uptime")
	if got.code != 0 || len(fake.submits) != 1 {
		t.Fatalf("run = %+v, submits %d", got, len(fake.submits))
	}
	sent := fake.submits[0]
	if !slices.Equal(sent.Targets.Groups, []string{"web", "db"}) || sent.Targets.Selector != "environment=production" || sent.ExpectTargetsHash == "" {
		t.Fatalf("submit = %+v", sent)
	}
	// The env narrows the groups: db-01 is in another env.
	if !strings.Contains(got.stderr, "Groups    web, db") || strings.Contains(got.stderr, "db-01") {
		t.Fatalf("preview = %s", got.stderr)
	}

	// An older server drops the groups and would run on the whole env.
	for _, args := range [][]string{
		{"run", "--group", "web", "--env", "production", "--yes", "--", "uptime"},
		{"run", "--group", "web", "--env", "any", "--on", "tier=web", "--yes", "--", "uptime"},
		{"run", "--group", "web", "--env", "any", "--yes", "--", "uptime"},
	} {
		old := newFake()
		old.groups = nil
		got := runCLI(t, old, runCfg{}, args...)
		if got.code == 0 || len(old.submits) != 0 || !strings.Contains(got.stderr, "did not apply --group") {
			t.Fatalf("%v on an old server = %+v, submits %d", args, got, len(old.submits))
		}
	}

	for _, extra := range [][]string{
		{"--group", "web", "--on", "web-01"}, {"--group", "web", "--on", "all"}, {"--group", "web", "--on", ""},
		{"--group", ""}, {"--group", "web", "--env", "production", "--on", "environment=staging"},
	} {
		fake := newFake()
		got := runCLI(t, fake, runCfg{}, append(append([]string{"run", "--yes"}, extra...), "--", "uptime")...)
		if got.code != 2 || len(fake.submits) != 0 {
			t.Errorf("%v = %+v", extra, got)
		}
	}
}
