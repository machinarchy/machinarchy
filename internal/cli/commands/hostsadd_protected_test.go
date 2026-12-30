package commands_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// hosts add trusts a key in a protected environment as hosts trust does: the
// confirmation is asked for, sent, and named when it is missing.
func TestHostsAddTrustsInAProtectedEnvironment(t *testing.T) {
	add := []string{"hosts", "add", "web-01", "10.0.0.5", "--access", "deploy", "--env", "prod", "--trust-fingerprint", keyA}
	run := func(scenario addScenario, terminal bool, stdin string, extra ...string) (result, *apiServer) {
		scenario.stages = []string{"pending", "key"}
		server := addServer(t, scenario)
		return addRun(t, server, terminal, stdin, append(append([]string{}, add...), extra...)...), server
	}

	got, server := run(addScenario{protected: true}, false, "", "--no-input", "--confirm-env", "prod")
	if got.code != 0 || !strings.Contains(server.body(http.MethodPost, trustPath), `"confirmEnvironment":["prod"]`) {
		t.Errorf("with --confirm-env = %+v, sent %s", got, server.body(http.MethodPost, trustPath))
	}
	got, server = run(addScenario{protected: true}, false, "", "--no-input")
	if got.code != clierr.ExitUsage || server.countOf(http.MethodPost, trustPath) != 0 || !strings.Contains(got.stderr, "--confirm-env prod") {
		t.Errorf("without --confirm-env = %+v", got)
	}
	got, server = run(addScenario{protected: true}, true, "prod\n")
	if got.code != 0 || !strings.Contains(got.stderr, "protected env") || !strings.Contains(server.body(http.MethodPost, trustPath), `"confirmEnvironment":["prod"]`) {
		t.Errorf("at a terminal = %+v, sent %s", got, server.body(http.MethodPost, trustPath))
	}
	// The server's own answer is not taken for a change of the host.
	got, _ = run(addScenario{trustError: "protected_environment_confirmation_required"}, false, "", "--no-input")
	if got.code == 0 || strings.Contains(got.stderr, "host changed") || !strings.Contains(got.stderr, "--confirm-env") {
		t.Errorf("the server holds it protected = %+v", got)
	}
	got, _ = run(addScenario{trustError: "conflict"}, false, "", "--no-input")
	if got.code == 0 || !strings.Contains(got.stderr, "the host changed while you were working on it") {
		t.Errorf("a host that changed = %+v", got)
	}
}
