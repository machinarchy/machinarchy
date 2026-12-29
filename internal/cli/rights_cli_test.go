package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/account"
	"github.com/machinarchy/machinarchy/internal/cli/commands/files"
	"github.com/machinarchy/machinarchy/internal/cli/commands/rights"
)

// whoami says the roles in single environments (ADR-131 §3).
func TestWhoamiSaysEnvironmentRoles(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/me" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"username":"ada","role":"reader","authMethod":"session","environmentRoles":[{"environmentId":2,"environment":"staging","role":"operator"}]}`))
	}))
	defer server.Close()
	options := cli.Options{Groups: []cli.CommandGroup{{ID: "test", Title: "Test", Commands: []cli.CommandBuilder{account.NewWhoamiCommand}}}}
	path := writeConfig(t, server.URL, "secret")

	got := run(t, options, "--config", path, "whoami")
	if got.code != 0 || !strings.Contains(got.stdout, "Role:           reader, and operator in staging\n") {
		t.Errorf("exit = %d:\n%s%s", got.code, got.stdout, got.stderr)
	}
	got = run(t, options, "--config", path, "whoami", "-o", "json")
	if got.code != 0 || !strings.Contains(got.stdout, `"environment": "staging"`) || !strings.Contains(got.stdout, `"role": "reader"`) {
		t.Errorf("exit = %d:\n%s%s", got.code, got.stdout, got.stderr)
	}
}

// A refusal that already says what is missing gets a next step about the role,
// not the one about API tokens.
func TestRoleRefusalHint(t *testing.T) {
	err := &api.Error{Status: 403, Message: "permission denied. This needs the operator role. You are a reader. An owner can change that."}
	if hint := err.ErrorHint(); !strings.Contains(hint, "machinarchy whoami") || strings.Contains(hint, "API tokens") {
		t.Errorf("hint = %q", hint)
	}
}

// rights shows who may do what, from the server's list (ADR-131 §4).
func TestRightsCommand(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/v1/environments" {
			_, _ = w.Write([]byte(`[{"id":2,"name":"staging"}]`))
			return
		}
		asked = append(asked, r.URL.RequestURI())
		may := `"may":[{"text":"See hosts","needs":"reader","where":"workspace"},{"text":"Run commands","needs":"operator","where":"environments"},{"text":"Write configurations","needs":"operator","where":"somewhere"},{"text":"Delete configurations","needs":"operator","where":"workspace"},{"text":"Invite people","needs":"owner","where":"workspace"}]`
		switch {
		case r.URL.Query().Get("who") == "nobody":
			_, _ = w.Write([]byte(`{"items":[],` + may + `}`))
		case r.URL.Query().Get("cursor") == "":
			_, _ = w.Write([]byte(`{"nextCursor":"1","items":[{"kind":"member","id":3,"name":"dev","role":"reader","environments":[{"environment":"default","role":"reader","from":"workspace"},{"environment":"staging","role":"operator","from":"environment"}]}],` + may + `}`))
		default:
			_, _ = w.Write([]byte(`{"items":[{"kind":"token","id":7,"name":"ci","user":"admin","role":"operator","only":"import","limited":true,"environments":[{"environment":"staging","role":"operator","from":"token"}]}],` + may + `}`))
		}
	}))
	defer server.Close()
	options := cli.Options{Groups: []cli.CommandGroup{{ID: "test", Title: "Test", Commands: []cli.CommandBuilder{rights.NewRightsCommand}}}}
	path := writeConfig(t, server.URL, "secret")

	got := run(t, options, "--config", path, "rights")
	for _, want := range []string{
		"dev", "member", "reader", "default: reader, staging: operator (set there)",
		"token of admin, only import", "operator, limited", "staging: operator (token)",
		"What each role may do", "Everybody signed in:\n  See hosts",
		"Operator in every environment of the hosts:\n  Run commands",
		"Operator in one environment at least:\n  Write configurations",
		"Operator in the whole workspace:\n  Delete configurations", "Owner:\n  Invite people",
	} {
		if !strings.Contains(got.stdout, want) {
			t.Errorf("output lacks %q:\n%s%s", want, got.stdout, got.stderr)
		}
	}
	got = run(t, options, "--config", path, "rights", "dev", "--env", "2", "-o", "json")
	if got.code != 0 || asked[len(asked)-1] != "/api/v1/rights?cursor=1&environment=staging&who=dev" ||
		!strings.Contains(got.stdout, `"name": "ci"`) || !strings.Contains(got.stdout, `"may"`) {
		t.Errorf("exit = %d, asked %v:\n%s%s", got.code, asked, got.stdout, got.stderr)
	}
	got = run(t, options, "--config", path, "rights", "nobody")
	if got.code != clierr.ExitNotFound || !strings.Contains(got.stderr, `no member or token is named "nobody"`) {
		t.Errorf("exit = %d:\n%s", got.code, got.stderr)
	}
}

// files lists what configurations name, and shows one file (ADR-132 §2).
func TestFilesCommand(t *testing.T) {
	var asked []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		asked = append(asked, r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[{"metadata":{"id":"h1","name":"web-01"},"spec":{},"status":{}}]}`))
		case "/api/v1/managed/files":
			_, _ = w.Write([]byte(`{"items":[{"path":"/etc/nginx/nginx.conf","configurationId":"c1","configuration":"nginx","latestVersion":4,"environments":[{"environment":"production","versions":[3],"hosts":2},{"environment":"staging","versions":[4],"hosts":1}],"hosts":3,"state":"drift","checkedAt":"2026-12-29T10:00:00Z"},{"path":"/etc/nginx/nginx.conf","configurationId":"c2","configuration":"spare","latestVersion":1,"environments":[],"hosts":0,"state":"unknown"}]}`))
		case "/api/v1/managed/files/entry":
			if r.URL.Query().Get("path") == "/etc/hidden" {
				_, _ = w.Write([]byte(`{"path":"/etc/hidden","configurations":[{"path":"/etc/hidden","configuration":"nginx","latestVersion":1,"version":1,"textHidden":true,"environments":[],"hosts":0,"state":"unknown","changes":[]}]}`))
				return
			}
			_, _ = w.Write([]byte(`{"path":"/etc/nginx/nginx.conf","configurations":[{"path":"/etc/nginx/nginx.conf","configuration":"nginx","latestVersion":4,"version":4,"mode":"0644","owner":"root","text":"server {\n  \u001b[31mlisten 80;\n}\n","environments":[{"environment":"staging","versions":[4],"hosts":1}],"hosts":1,"state":"compliant","changes":[{"version":4,"change":"changed","at":"2026-12-20T09:00:00Z","by":"dev","commit":"0123456789abcdef0123456789abcdef01234567"},{"version":1,"change":"added","at":"2026-12-01T09:00:00Z","by":"admin"}]}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	options := cli.Options{Groups: []cli.CommandGroup{{ID: "test", Title: "Test", Commands: []cli.CommandBuilder{files.NewFilesCommand}}}}
	path := writeConfig(t, server.URL, "secret")
	has := func(got result, wants ...string) {
		t.Helper()
		for _, want := range wants {
			if got.code != 0 || !strings.Contains(got.stdout, want) {
				t.Errorf("exit %d, output lacks %q:\n%s%s", got.code, want, got.stdout, got.stderr)
			}
		}
	}

	has(run(t, options, "--config", path, "files"), "/etc/nginx/nginx.conf", "nginx", "spare",
		"production: 3, staging: 4", "differs", "not checked")
	has(run(t, options, "--config", path, "files", "--host", "web-01"), "differs")
	if asked[len(asked)-1] != "/api/v1/managed/files?host=h1" {
		t.Errorf("asked %v", asked)
	}
	shown := run(t, options, "--config", path, "files", "show", "/etc/nginx/nginx.conf")
	has(shown, "nginx, version 4", "mode 0644, owner root", "staging: version 4 on 1 host", "same",
		"0123456789ab", "dev", "added", "  listen 80;")
	if strings.Contains(shown.stdout, "\x1b") {
		t.Errorf("an escape sequence of the file reaches the terminal: %q", shown.stdout)
	}
	has(run(t, options, "--config", path, "files", "show", "/etc/hidden"), "Your role does not show the text")
	has(run(t, options, "--config", path, "files", "show", "/etc/nginx/nginx.conf", "-o", "json"), `"changes"`)
}
