package commands_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
)

// configServer serves one active revision (7) and accepts a publish with
// publishStatus.
func configServer(t *testing.T, enabled bool, publishStatus int) *apiServer {
	t.Helper()
	active := map[string]any{"revision": map[string]any{"revision": 7, "config": map[string]any{
		"ssh":        map[string]any{"allowedPorts": []int{22}},
		"operations": map[string]any{"enabled": enabled, "workers": 2, "allowedPrograms": []string{"uptime"}},
	}}}
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(active)
		case r.URL.Path == "/api/v1/runtime-config/validate":
			_, _ = w.Write([]byte(`{"valid":true}`))
		case publishStatus >= 400:
			w.WriteHeader(publishStatus)
			_, _ = w.Write([]byte(`{"error":"configuration revision conflict"}`))
		default:
			w.WriteHeader(publishStatus)
			_, _ = w.Write([]byte(`{"revision":8}`))
		}
	})
}

// allow runs "runtime-config allow"; stdin is typed on a terminal when it is
// not empty.
func allow(t *testing.T, server *apiServer, stdin string, args ...string) result {
	t.Helper()
	isolate(t)
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), cli.Options{
		Streams:    cli.IOStreams{In: strings.NewReader(stdin), Out: &out, ErrOut: &errOut},
		Groups:     commands.DefaultGroups(),
		IsTerminal: func(io.Reader) bool { return stdin != "" },
	}, append([]string{"--config", writeConfig(t, server.URL, "tok-1"), "runtime-config", "allow"}, args...))
	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

type published struct {
	ExpectedRevision uint64 `json:"expectedRevision"`
	Config           struct {
		SSH        map[string]any `json:"ssh"`
		Operations struct {
			Enabled         bool     `json:"enabled"`
			AllowedPrograms []string `json:"allowedPrograms"`
		} `json:"operations"`
	} `json:"config"`
}

func publishedBody(t *testing.T, server *apiServer) published {
	t.Helper()
	var body published
	if err := json.Unmarshal(server.lastOf(http.MethodPut, "/api/v1/runtime-config").Body, &body); err != nil {
		t.Fatalf("no publish: %v", err)
	}
	return body
}

func TestAllowAddsOneEntryAfterAsking(t *testing.T) {
	server := configServer(t, true, 201)

	got := allow(t, server, "y\n", "systemctl  status {unit}")

	if got.code != 0 {
		t.Fatalf("result = %+v", got)
	}
	for _, want := range []string{"uptime", "systemctl status {unit}", "[y/N]"} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("stderr lacks %q: %s", want, got.stderr)
		}
	}
	body := publishedBody(t, server)
	if body.ExpectedRevision != 7 || !body.Config.Operations.Enabled || body.Config.SSH["allowedPorts"] == nil ||
		strings.Join(body.Config.Operations.AllowedPrograms, "|") != "uptime|systemctl status {unit}" {
		t.Fatalf("published %+v", body)
	}
}

func TestAllowChangesNothingUnlessConfirmed(t *testing.T) {
	for name, test := range map[string]struct {
		stdin string
		args  []string
		code  int
	}{
		"declined":                      {"n\n", []string{"df -h {path}"}, clierr.ExitFailure},
		"no terminal":                   {"", []string{"df -h {path}"}, clierr.ExitUsage},
		"any program, only --yes":       {"", []string{"*", "--yes"}, clierr.ExitUsage},
		"any arguments, only --yes":     {"", []string{"rm *", "--yes"}, clierr.ExitUsage},
		"any arguments, y typed":        {"y\n", []string{"rm *"}, clierr.ExitFailure},
		"another name confirmed":        {"", []string{"rm *", "--confirm", "df *"}, clierr.ExitUsage},
		"already there":                 {"", []string{"uptime"}, 0},
		"two lines":                     {"", []string{"uptime\nrm *", "--yes"}, clierr.ExitUsage},
		"nothing":                       {"", []string{"  ", "--yes"}, clierr.ExitUsage},
		"dry run is not supported here": {"", []string{"df", "--dry-run"}, clierr.ExitUsage},
	} {
		t.Run(name, func(t *testing.T) {
			server := configServer(t, true, 201)

			got := allow(t, server, test.stdin, test.args...)

			if got.code != test.code {
				t.Fatalf("code = %d, want %d: %+v", got.code, test.code, got)
			}
			if server.saw(http.MethodPut, "/api/v1/runtime-config") {
				t.Fatal("published")
			}
		})
	}
}

func TestAllowWideEntryIsTypedAgain(t *testing.T) {
	for _, test := range []struct {
		stdin string
		args  []string
	}{
		{"backup.sh *\n", []string{"backup.sh *"}},
		{"", []string{"*", "--confirm", "*"}},
	} {
		server := configServer(t, true, 201)

		got := allow(t, server, test.stdin, test.args...)

		if got.code != 0 || !server.saw(http.MethodPut, "/api/v1/runtime-config") {
			t.Fatalf("%v: %+v", test.args, got)
		}
	}
}

func TestAllowWithExecutionOffDoesNotTurnItOn(t *testing.T) {
	server := configServer(t, false, 201)

	got := allow(t, server, "", "df -h {path}", "--yes")

	if got.code != 0 || !strings.Contains(got.stdout+got.stderr, "Execution is off") {
		t.Fatalf("result = %+v", got)
	}
	if publishedBody(t, server).Config.Operations.Enabled {
		t.Fatal("execution was turned on")
	}
}

func TestAllowDoesNotOverwriteANewerRevision(t *testing.T) {
	server := configServer(t, true, 409)

	got := allow(t, server, "", "df", "--yes")

	if got.code != clierr.ExitConflict || server.countOf(http.MethodPut, "/api/v1/runtime-config") != 1 {
		t.Fatalf("result = %+v", got)
	}
}

func TestAllowTellsWhoIsNotAnOwnerToAskOne(t *testing.T) {
	server := newAPIServer(t, jsonReply(403, `{"error":"owner role required"}`))

	got := allow(t, server, "", "cat /tmp/$(id)", "--yes")

	// The suggested line must not let a shell run what the entry holds.
	if got.code != clierr.ExitAuth || !strings.Contains(got.stderr, "allow 'cat /tmp/$(id)'") {
		t.Fatalf("result = %+v", got)
	}
}

// The hint for a script names the entry so that a shell passes it unchanged.
func TestAllowWideEntryHintIsQuotedForAShell(t *testing.T) {
	server := configServer(t, true, 201)

	got := allow(t, server, "", "systemctl *", "--yes")

	if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "--confirm 'systemctl *'") {
		t.Fatalf("result = %+v", got)
	}
}
