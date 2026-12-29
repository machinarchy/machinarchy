package cli_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/account"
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
