package commands_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

// A token for a CI job that can only import (ADR-128 §7).
func TestTokensCreateOnlyImport(t *testing.T) {
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":7,"name":"ci","role":"operator","only":"import","createdAt":"2026-11-25T10:00:00Z","token":"mch_pat_secret"}`))

			return
		}
		_, _ = w.Write([]byte(`[{"id":7,"name":"ci","role":"operator","only":"import","createdAt":"2026-11-25T10:00:00Z"},{"id":6,"name":"old","role":"operator","createdAt":"2026-11-25T10:00:00Z"}]`))
	})
	config := seed(t, server.URL, cred.Credential{Kind: cred.KindSession, Secret: "sess-owner"})

	got := runAuth(t, authRun{config: config}, "tokens", "create", "ci", "--only", "import", "--env", "staging", "--expires", "1d")
	if got.code != 0 || !strings.Contains(got.stdout, "only import") || !strings.Contains(got.stdout, "mch_pat_secret") {
		t.Fatalf("result = %+v", got)
	}
	var body map[string]any
	if err := json.Unmarshal(server.last(t).Body, &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"name": "ci", "role": "operator", "only": "import", "expiresInHours": 24.0, "environments": []any{map[string]any{"environment": "staging"}}}
	if !reflect.DeepEqual(body, want) {
		t.Errorf("sent %v, want %v", body, want)
	}

	if list := runAuth(t, authRun{config: config}, "tokens"); strings.Count(list.stdout, "operator (only import)") != 1 {
		t.Errorf("list = %+v", list)
	}
	sent := server.count()
	for _, args := range [][]string{{"--only", "export"}, {"--only", "import", "--role", "reader"}, {"--only", ""}} {
		if got := runAuth(t, authRun{config: config}, append([]string{"tokens", "create", "ci"}, args...)...); got.code != clierr.ExitUsage {
			t.Errorf("%v = %+v", args, got)
		}
	}
	if server.count() != sent {
		t.Error("a refused command asked the server")
	}
}
