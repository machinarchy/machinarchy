package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestHostsPackages(t *testing.T) {
	routes := map[string]string{
		"GET /api/v1/environments":  `[{"id":1,"name":"production","description":""}]`,
		"GET /api/v1/managed/hosts": `{"items":[` + hostJSON("h1", "web-01", 1, "prof", "Active", "True", "Ready", `{}`) + `,` + hostJSON("h2", "web-02", 1, "prof", "Active", "True", "Ready", `{}`) + `]}`,
		"GET /api/v1/managed/hosts/h1/packages": `{"inventory":{"collectedAt":"2026-11-26T10:00:00Z","manager":"dpkg","truncated":true,` +
			`"packages":[{"name":"bash","version":"5.2\u001b[31m","architecture":"amd64"},{"name":"tzdata","version":"2026a"}]}}`,
		"GET /api/v1/managed/hosts/h2/packages": `{"inventory":null}`,
	}
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.Method+" "+r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	config := writeConfig(t, server.URL, "tok")
	run := func(args ...string) string {
		t.Helper()
		got := execute(t, nil, "", append([]string{"--config", config, "hosts", "packages"}, args...)...)
		if got.code != 0 {
			t.Fatalf("%v = %+v", args, got)
		}
		return got.stdout
	}
	table := run("web-01")
	for _, want := range []string{"2 packages (dpkg)", "Incomplete", "bash", "amd64", "tzdata"} {
		if !strings.Contains(table, want) {
			t.Errorf("missing %q in:\n%s", want, table)
		}
	}
	if strings.ContainsRune(table, '\x1b') {
		t.Errorf("a package reached the terminal unsanitised: %q", table)
	}
	if out := run("web-01", "-o", "json"); !strings.Contains(out, `"truncated": true`) || !strings.Contains(out, `"name": "tzdata"`) {
		t.Errorf("json = %s", out)
	}
	if out := run("web-02"); !strings.Contains(out, "No package inventory") {
		t.Errorf("without an inventory = %s", out)
	}
	if out := run("web-02", "-o", "json"); !strings.Contains(out, `"inventory": null`) {
		t.Errorf("json without an inventory = %s", out)
	}
}
