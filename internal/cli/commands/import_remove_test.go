package commands_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func TestImportsRemove(t *testing.T) {
	var sent []api.ImportRemovalRequest
	var server *apiServer
	var protected []string
	changed := false
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var request api.ImportRemovalRequest
		if r.URL.Path != "/api/v1/managed/imports/shop/remove" || r.Method != http.MethodPost || json.Unmarshal(server.last(t).Body, &request) != nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))

			return
		}
		sent = append(sent, request)
		if changed && !request.ValidateOnly {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"something changed","code":"conflict"}`))

			return
		}
		_ = json.NewEncoder(w).Encode(api.ImportRemoval{Name: "shop", ValidateOnly: request.ValidateOnly, Hash: "h1", ConfirmEnvironment: protected, Lines: []api.ImportRemovalLine{
			{Action: "goes", Kind: "host", Name: "web-01", Env: "staging"}, {Action: "stays", Kind: "host", Name: "web-02", Env: "staging", Why: "it was there before the import\x1b[2J"}}})
	})
	config := twoCredentials(t, server)
	remove := func(run authRun, more ...string) authResult {
		sent = nil
		run.config = config

		return runAuth(t, run, append([]string{"imports", "remove", "shop"}, more...)...)
	}

	got := remove(authRun{terminal: true, stdin: "shop\n"})
	if got.code != 0 || !strings.Contains(got.stdout, "Removed shop: 1 thing went, 1 stayed.") || !strings.Contains(got.stderr, "goes   host        staging/web-01") ||
		!strings.Contains(got.stderr, "it was there before the import") || !strings.Contains(got.stderr, "machinarchy hosts remove web-02 --env staging") || strings.Contains(got.stderr, "\x1b[2J") {
		t.Fatalf("%+v", got.result)
	}
	if len(sent) != 2 || !sent[0].ValidateOnly || sent[1].ValidateOnly || sent[1].ExpectHash != "h1" {
		t.Errorf("sent %+v", sent)
	}
	if got := remove(authRun{}, "--confirm", "shop"); got.code != 0 || len(sent) != 2 {
		t.Errorf("--confirm: %+v, sent %+v", got.result, sent)
	}

	// Nothing is removed by a look, without the name, or with another one.
	if got := remove(authRun{}, "--dry-run"); got.code != 0 || len(sent) != 1 || !sent[0].ValidateOnly || !strings.Contains(got.stdout, "web-01") {
		t.Errorf("--dry-run: %+v, sent %+v", got.result, sent)
	}
	for _, args := range [][]string{{"--yes"}, {"--confirm", "other"}, {"--yes", "--confirm", "web-01"}} {
		if got := remove(authRun{}, args...); got.code != clierr.ExitUsage || len(sent) != 1 {
			t.Errorf("%v: %+v, sent %+v", args, got.result, sent)
		}
	}
	if got := remove(authRun{terminal: true, stdin: "y\n"}); got.code == 0 || len(sent) != 1 {
		t.Errorf("y: %+v, sent %+v", got.result, sent)
	}

	protected = []string{"staging"}
	if got := remove(authRun{}, "--confirm", "shop"); got.code == 0 || len(sent) != 1 {
		t.Errorf("a protected environment: %+v, sent %+v", got.result, sent)
	}
	if got := remove(authRun{}, "--confirm", "shop", "--confirm-env", "staging"); got.code != 0 || len(sent) != 2 || len(sent[1].ConfirmEnvironment) != 1 {
		t.Errorf("--confirm-env: %+v, sent %+v", got.result, sent)
	}
	protected, changed = nil, true
	if got := remove(authRun{}, "--confirm", "shop"); got.code != clierr.ExitConflict || len(sent) != 3 || !strings.Contains(got.stderr, "This is the list now") {
		t.Errorf("changed: %+v, sent %+v", got.result, sent)
	}
	if got := runAuth(t, authRun{config: config}, "imports", "remove", "none", "--confirm", "none"); got.code != clierr.ExitNotFound {
		t.Errorf("unknown: %+v", got.result)
	}
}
