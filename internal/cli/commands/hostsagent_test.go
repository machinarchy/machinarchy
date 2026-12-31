package commands_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil/testutil"
)

const agentHostJSON = `{"metadata":{"id":"h7","name":"web-01","revision":1},"spec":{"accessProfileId":"prof-1"},"status":{"phase":"Pending"}}`

// agentServer serves the routes the agent path uses. noGateway makes the controller key answer 503.
func agentServer(t *testing.T, noGateway, existingEntry bool, agentURL ...string) *apiServer {
	t.Helper()
	// An older server sends no agentUrl.
	named := ""
	if len(agentURL) > 0 {
		named = `"agentUrl":"` + agentURL[0] + `",`
	}
	write := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/agents/controller-key":
			if noGateway {
				write(w, 503, `{"error":"no agent gateway"}`)
				return
			}
			write(w, 200, `{"publicKey":"KEY1","publicKeys":["KEY1","KEY2"]}`)
		case "GET /api/v1/managed/access-profiles":
			if existingEntry {
				write(w, 200, `{"items":[{"id":"prof-1","name":"agents","currentRevision":1}]}`)
				return
			}
			write(w, 200, `{"items":[]}`)
		case "GET /api/v1/managed/access-profiles/prof-1":
			write(w, 200, `{"id":"prof-1","name":"agents","currentRevision":1,"spec":{"connectorKind":"agent"}}`)
		case "POST /api/v1/managed/access-profiles":
			write(w, 201, `{"id":"prof-1","name":"agents","currentRevision":1}`)
		case "POST /api/v1/managed/hosts":
			write(w, 201, agentHostJSON)
		case "GET /api/v1/managed/hosts":
			write(w, 200, `{"items":[`+agentHostJSON+`]}`)
		case "POST /api/v1/agents/enrollment-tokens":
			write(w, 201, `{`+named+`"id":"tok-2","hostId":"h7","createdAt":"2026-11-26T10:00:00Z","expiresAt":"2099-01-01T00:00:00Z","token":"SECRET-TOKEN"}`)
		case "GET /api/v1/agents/enrollment-tokens":
			write(w, 200, `{"items":[{"id":"tok-1","hostId":"h7","expiresAt":"2099-01-01T00:00:00Z"},{"id":"tok-2","hostId":"h7","expiresAt":"2099-01-01T00:00:00Z"},{"id":"tok-3","hostId":"other","expiresAt":"2099-01-01T00:00:00Z"}]}`)
		case "DELETE /api/v1/agents/enrollment-tokens/tok-1", "DELETE /api/v1/agents/enrollment-tokens/tok-2", "POST /api/v1/agents/agent-3f9/revoke":
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, 404, `{"error":"no route","code":"not_found"}`)
		}
	})
}

func agentRun(t *testing.T, server *apiServer, terminal bool, stdin string, args ...string) result {
	t.Helper()
	isolate(t)
	cfg := writeConfig(t, server.URL, "tok")
	var out, errOut bytes.Buffer
	code := cli.Run(context.Background(), cli.Options{
		Streams:    cli.IOStreams{In: strings.NewReader(stdin), Out: &out, ErrOut: &errOut},
		Groups:     commands.DefaultGroups(),
		IsTerminal: func(io.Reader) bool { return terminal },
	}, append([]string{"--config", cfg}, args...))

	return result{code: code, stdout: out.String(), stderr: errOut.String()}
}

func decodeBlob(t *testing.T, stdout string) string {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(stdout))
	if err != nil {
		t.Fatalf("stdout is not one base64 blob: %v (%q)", err, stdout)
	}

	return string(raw)
}

const wantInstallCommand = "(d=$(mktemp -d) && trap 'rm -rf \"$d\"' EXIT INT && cd \"$d\" && " +
	"curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 " +
	"--remote-name https://github.com/machinarchy/machinarchy-agent/releases/latest/download/install.sh && sudo bash install.sh "

func TestHostsEnrollPrintsBlobOnStdoutOnly(t *testing.T) {
	server := agentServer(t, false, true)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input")
	if got.code != 0 {
		t.Fatalf("enroll = %+v", got)
	}
	blob := decodeBlob(t, got.stdout)
	// The agent refuses to start when the removed name setting is present.
	if strings.Contains(blob, "MACHINARCHY_AGENT_NAME") {
		t.Errorf("blob sets a setting the agent refuses:\n%s", blob)
	}
	for _, want := range []string{"MACHINARCHY_AGENT_SERVER_URL=", "MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=KEY1,KEY2", "MACHINARCHY_AGENT_ENROLLMENT_TOKEN=SECRET-TOKEN"} {
		if !strings.Contains(blob, want) {
			t.Errorf("blob lacks %q:\n%s", want, blob)
		}
	}
	if !strings.Contains(got.stderr, wantInstallCommand+"--blob-stdin --start)\n") {
		t.Errorf("stderr lacks the one install command: %s", got.stderr)
	}
	if strings.Contains(got.stderr, "SECRET-TOKEN") || strings.Contains(got.stderr, got.stdout) {
		t.Errorf("the token or blob leaked to stderr: %s", got.stderr)
	}
	if strings.Contains(got.stderr, "NATS") || strings.Contains(got.stderr, "does not report") {
		t.Errorf("stderr still mentions a broker: %s", got.stderr)
	}
}

func TestHostsEnrollTokenOutIsPrivateAndNeverOverwrites(t *testing.T) {
	server := agentServer(t, false, true)
	path := filepath.Join(t.TempDir(), "web-01.blob")
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--token-out", path)
	if got.code != 0 || strings.TrimSpace(got.stdout) != "" {
		t.Fatalf("enroll --token-out = %+v", got)
	}
	testutil.WantPrivate(t, path)
	if !strings.Contains(got.stderr, wantInstallCommand+"--blob-file \"$OLDPWD/agent.blob\" --start)\n") {
		t.Errorf("stderr lacks the one install command: %s", got.stderr)
	}
	data, _ := os.ReadFile(path)
	if !strings.Contains(decodeBlob(t, string(data)), "SECRET-TOKEN") {
		t.Errorf("file does not hold the blob")
	}

	before := server.countOf("POST", "/api/v1/agents/enrollment-tokens")
	again := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--token-out", path)
	if again.code == 0 || server.countOf("POST", "/api/v1/agents/enrollment-tokens") != before {
		t.Errorf("an existing file must be refused before a token is issued: %+v", again)
	}
}

func TestHostsEnrollRevokeOldKeepsTheNewTokenAndOtherHosts(t *testing.T) {
	server := agentServer(t, false, true)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--revoke-old")
	if got.code != 0 || server.countOf("DELETE", "/api/v1/agents/enrollment-tokens/tok-1") != 1 ||
		server.countOf("DELETE", "/api/v1/agents/enrollment-tokens/tok-2") != 0 || server.countOf("DELETE", "/api/v1/agents/enrollment-tokens/tok-3") != 0 {
		t.Fatalf("revoke-old = %+v", got)
	}
}

func TestHostsEnrollRefusesWithoutGatewayAndBadTTL(t *testing.T) {
	server := agentServer(t, true, true)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input")
	if got.code == 0 || !strings.Contains(got.stderr, "no agent gateway") || server.countOf("POST", "/api/v1/agents/enrollment-tokens") != 0 {
		t.Errorf("no gateway = %+v", got)
	}
	got = agentRun(t, agentServer(t, false, true), false, "", "hosts", "enroll", "web-01", "--no-input", "--ttl", "10s")
	if got.code != 2 {
		t.Errorf("bad ttl exit = %d", got.code)
	}
}

func TestHostsAddAgentRegistersAndIssues(t *testing.T) {
	server := agentServer(t, false, false)
	got := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--tag", "tier=web", "--no-input")
	if got.code != 0 {
		t.Fatalf("add --agent = %+v", got)
	}
	if server.countOf("POST", "/api/v1/managed/access-profiles") != 1 || server.countOf("POST", "/api/v1/managed/hosts") != 1 {
		t.Errorf("expected the shared agents entry and the host to be created")
	}
	body := string(server.lastOf("POST", "/api/v1/managed/hosts").Body)
	if !strings.Contains(body, `"accessProfileId":"prof-1"`) || strings.Contains(body, "endpoint") || !strings.Contains(body, "tier") {
		t.Errorf("host body = %s", body)
	}
	if !strings.Contains(decodeBlob(t, got.stdout), "SECRET-TOKEN") {
		t.Errorf("no blob on stdout: %q", got.stdout)
	}

	// An existing "agents" entry is reused, an address is refused, no gateway changes nothing.
	server = agentServer(t, false, true)
	if got := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--no-input"); got.code != 0 || server.countOf("POST", "/api/v1/managed/access-profiles") != 0 {
		t.Errorf("reuse = %+v", got)
	}
	if got := agentRun(t, agentServer(t, false, true), false, "", "hosts", "add", "web-01", "10.0.0.5", "--agent", "--no-input"); got.code != 2 {
		t.Errorf("address with --agent exit = %d", got.code)
	}
	server = agentServer(t, true, false)
	if got := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--no-input"); got.code == 0 || server.countOf("POST", "/api/v1/managed/hosts") != 0 {
		t.Errorf("no gateway must create nothing: %+v", got)
	}
}

func TestHostsRevokeAgentNeedsTypedNameAndID(t *testing.T) {
	server := agentServer(t, false, true)
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--yes"); got.code != 2 {
		t.Errorf("without --agent-id exit = %d", got.code)
	}
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--agent-id", "agent-3f9", "--no-input", "--yes"); got.code == 0 || server.countOf("POST", "/api/v1/agents/agent-3f9/revoke") != 0 {
		t.Errorf("--yes must not be enough: %+v", got)
	}
	got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--agent-id", "agent-3f9", "--no-input", "--confirm", "web-01")
	if got.code != 0 || server.countOf("POST", "/api/v1/agents/agent-3f9/revoke") != 1 || !strings.Contains(got.stdout, "Not done") {
		t.Errorf("revoke = %+v", got)
	}
}

func (s *apiServer) lastOf(method, path string) apiRequest {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.requests) - 1; i >= 0; i-- {
		if s.requests[i].Method == method && s.requests[i].Path == path {
			return s.requests[i]
		}
	}

	return apiRequest{}
}

func TestHostsEnrollBlobHoldsServerURLTokenAndKeyOnly(t *testing.T) {
	server := agentServer(t, false, true)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input")
	if got.code != 0 {
		t.Fatalf("enroll = %+v", got)
	}
	blob := decodeBlob(t, got.stdout)
	for _, want := range []string{"MACHINARCHY_AGENT_SERVER_URL=" + server.URL, "MACHINARCHY_AGENT_ENROLLMENT_TOKEN=SECRET-TOKEN", "MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=KEY1,KEY2"} {
		if !strings.Contains(blob, want) {
			t.Errorf("blob lacks %q: %s", want, blob)
		}
	}
	if strings.Contains(strings.ToLower(blob+got.stderr), "nats") || strings.Contains(got.stderr, "not reported by this server") {
		t.Errorf("no broker value may appear: blob=%s stderr=%s", blob, got.stderr)
	}
	if strings.Contains(got.stderr, "SECRET-TOKEN") {
		t.Errorf("the token must not be repeated in the instructions: %s", got.stderr)
	}
}

func TestRetiredBrokerFlagsAreRefusedWithReplacement(t *testing.T) {
	server := agentServer(t, false, true)
	for _, args := range [][]string{
		{"hosts", "enroll", "web-01", "--nats-url", "tls://b:4222"},
		{"hosts", "enroll", "web-01", "--nats-creds-file", "x"},
		{"hosts", "enroll", "web-01", "--remember"},
		{"hosts", "add", "web-01", "--agent", "--nats-url", "tls://b:4222"},
	} {
		got := agentRun(t, server, false, "", append(args, "--no-input")...)
		if got.code != 2 || !strings.Contains(got.stderr, "was removed") || !strings.Contains(got.stderr, "machinarchy hosts enroll NAME") {
			t.Errorf("%v: %+v", args, got)
		}
		if server.countOf("POST", "/api/v1/agents/enrollment-tokens") != 0 || server.countOf("POST", "/api/v1/managed/hosts") != 0 {
			t.Fatalf("%v: something was sent for a refused request", args)
		}
	}
}

// revokeByNameServer answers the routes `hosts revoke-agent NAME` needs, with
// the given enrolment tokens and agents (raw JSON arrays).
func revokeByNameServer(t *testing.T, tokens, agents string) *apiServer {
	t.Helper()
	write := func(w http.ResponseWriter, status int, body string) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/managed/hosts":
			write(w, 200, `{"items":[`+agentHostJSON+`]}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/agents/enrollment-tokens":
			write(w, 200, `{"items":`+tokens+`}`)
		case r.Method == "GET" && r.URL.Path == "/api/v1/agents":
			write(w, 200, `{"items":`+agents+`}`)
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/api/v1/agents/") && strings.HasSuffix(r.URL.Path, "/revoke"):
			w.WriteHeader(http.StatusNoContent)
		default:
			write(w, 404, `{"error":"no route","code":"not_found"}`)
		}
	})
}

func TestHostsRevokeAgentFindsTheAgentByHostName(t *testing.T) {
	const exp = `"expiresAt":"2099-01-01T00:00:00Z"`
	tokens := `[{"id":"t1","hostId":"h7","usedByAgent":"agent-old",` + exp + `},{"id":"t2","hostId":"h7","usedByAgent":"agent-new",` + exp + `},` +
		`{"id":"t3","hostId":"h7",` + exp + `},{"id":"t4","hostId":"other","usedByAgent":"agent-x",` + exp + `}]`
	agents := `[{"id":"agent-old","revokedAt":"2026-11-01T00:00:00Z"},{"id":"agent-new"},{"id":"agent-x"}]`

	server := revokeByNameServer(t, tokens, agents)
	got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--confirm", "web-01")
	if got.code != 0 || server.countOf("POST", "/api/v1/agents/agent-new/revoke") != 1 ||
		server.countOf("POST", "/api/v1/agents/agent-old/revoke") != 0 || server.countOf("POST", "/api/v1/agents/agent-x/revoke") != 0 {
		t.Fatalf("revoke by name = %+v", got)
	}

	// Typing the name is still required: --yes is not enough.
	server = revokeByNameServer(t, tokens, agents)
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--yes"); got.code == 0 || server.countOf("POST", "/api/v1/agents/agent-new/revoke") != 0 {
		t.Fatalf("--yes must not be enough: %+v", got)
	}

	// --agent-id overrides the lookup.
	server = revokeByNameServer(t, tokens, agents)
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--agent-id", "agent-old", "--no-input", "--confirm", "web-01"); got.code != 0 ||
		server.countOf("POST", "/api/v1/agents/agent-old/revoke") != 1 {
		t.Fatalf("override = %+v", got)
	}
}

// The server says which agent serves a host: used tokens are deleted after a
// while, and an agent that another one replaced is not the host's any more.
func TestHostsRevokeAgentAsksWhichAgentServesTheHost(t *testing.T) {
	const exp = `"expiresAt":"2099-01-01T00:00:00Z"`
	replaced := `[{"id":"t1","hostId":"h7","usedByAgent":"agent-old",` + exp + `},{"id":"t2","hostId":"h7","usedByAgent":"agent-new",` + exp + `}]`
	for name, tokens := range map[string]string{"token deleted": `[]`, "agent replaced": replaced} {
		server := revokeByNameServer(t, tokens, `[{"id":"agent-old"},{"id":"agent-x","hostId":"other"},{"id":"agent-new","hostId":"h7"}]`)
		got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--confirm", "web-01")
		if got.code != 0 || server.countOf("POST", "/api/v1/agents/agent-new/revoke") != 1 {
			t.Errorf("%s = %+v", name, got)
		}
	}
	server := revokeByNameServer(t, `[]`, `[{"id":"agent-new","hostId":"h7","revokedAt":"2026-11-01T00:00:00Z"}]`)
	if got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--confirm", "web-01"); got.code == 0 {
		t.Errorf("a revoked agent was revoked again: %+v", got)
	}
}

func TestHostsRevokeAgentRefusesWhenAmbiguousOrUnknown(t *testing.T) {
	const exp = `"expiresAt":"2099-01-01T00:00:00Z"`
	two := `[{"id":"t1","hostId":"h7","usedByAgent":"agent-a",` + exp + `},{"id":"t2","hostId":"h7","usedByAgent":"agent-b",` + exp + `}]`
	for name, tokens := range map[string]string{
		"two active agents":  two,
		"no used token":      `[{"id":"t1","hostId":"h7",` + exp + `}]`,
		"old server no host": `[{"id":"t1","usedByAgent":"agent-a",` + exp + `}]`,
	} {
		server := revokeByNameServer(t, tokens, `[{"id":"agent-a"},{"id":"agent-b"}]`)
		got := agentRun(t, server, false, "", "hosts", "revoke-agent", "web-01", "--no-input", "--confirm", "web-01")
		if got.code != 2 || !strings.Contains(got.stderr, "--agent-id") {
			t.Errorf("%s: %+v", name, got)
		}
		for _, id := range []string{"agent-a", "agent-b"} {
			if server.countOf("POST", "/api/v1/agents/"+id+"/revoke") != 0 {
				t.Errorf("%s: revoked %s without being sure", name, id)
			}
		}
	}
}

func TestHostsEnrollAgentURL(t *testing.T) {
	server := agentServer(t, false, true)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--agent-url", "https://agents.example.com:9443")
	if got.code != 0 || !strings.Contains(decodeBlob(t, got.stdout), "MACHINARCHY_AGENT_SERVER_URL=https://agents.example.com:9443\n") {
		t.Fatalf("enroll --agent-url = %+v", got)
	}
	issued := server.countOf("POST", "/api/v1/agents/enrollment-tokens")
	for _, bad := range []string{"agents.example.com", "grpc://a.example", "https://user:pw@a.example", "https://a.example/path", "https://a.example\nLD_PRELOAD=/x"} {
		got = agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--agent-url", bad)
		if got.code != 2 {
			t.Errorf("--agent-url %q = %+v", bad, got)
		}
	}
	if server.countOf("POST", "/api/v1/agents/enrollment-tokens") != issued {
		t.Error("a token was issued for a refused agent URL")
	}
}

// ADR-135 §2: --agent-url wins, then the server's address, then the CLI's own;
// an address only the same machine reaches is warned about.
func TestHostsEnrollAgentAddress(t *testing.T) {
	const warning = "only the machine it runs on can reach"
	for name, tc := range map[string]struct {
		server []string
		args   []string
		want   string // empty: the CLI's own, which is loopback here
		warns  bool
	}{
		"older server":       {nil, nil, "", true},
		"the server's":       {[]string{"https://ops.example.com:9443"}, nil, "https://ops.example.com:9443", false},
		"the flag wins":      {[]string{"https://ops.example.com:9443"}, []string{"--agent-url", "https://10.0.0.5:9443"}, "https://10.0.0.5:9443", false},
		"server says local":  {[]string{"https://localhost:9443"}, nil, "https://localhost:9443", true},
		"flag says loopback": {nil, []string{"--agent-url", "https://[::1]:9443"}, "https://[::1]:9443", true},
		"unspecified":        {[]string{"https://0.0.0.0:9443"}, nil, "https://0.0.0.0:9443", true},
		"a name under it":    {[]string{"https://ops.LocalHost.:9443"}, nil, "https://ops.LocalHost.:9443", true},
	} {
		t.Run(name, func(t *testing.T) {
			server := agentServer(t, false, true, tc.server...)
			got := agentRun(t, server, false, "", append([]string{"hosts", "enroll", "web-01", "--no-input"}, tc.args...)...)
			if got.code != 0 {
				t.Fatalf("enroll = %+v", got)
			}
			want := tc.want
			if want == "" {
				want = server.URL
			}
			if blob := decodeBlob(t, got.stdout); !strings.Contains(blob, "MACHINARCHY_AGENT_SERVER_URL="+want+"\n") {
				t.Errorf("blob lacks the address %s:\n%s", want, blob)
			}
			if warned := strings.Contains(got.stderr, warning); warned != tc.warns {
				t.Errorf("warned = %v, want %v: %s", warned, tc.warns, got.stderr)
			}
		})
	}
}

// What a server sends goes into a file the machine reads: a shape the agent
// would refuse stops the command and takes the token back.
func TestHostsEnrollRefusesABadServerAddress(t *testing.T) {
	server := agentServer(t, false, true, `https://ops.example.com\nMACHINARCHY_AGENT_ENVIRONMENT=development`)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input")
	if got.code == 0 || got.stdout != "" || server.countOf("DELETE", "/api/v1/agents/enrollment-tokens/tok-2") != 1 {
		t.Fatalf("enroll = %+v", got)
	}
}

// installServer is agentServer for a server that hands out the installer too.
func installServer(t *testing.T, token, installURL string) *apiServer {
	t.Helper()
	older := agentServer(t, false, true)
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/agents/controller-key":
			_, _ = w.Write([]byte(`{"publicKeys":["KEY1"],"installUrl":"` + installURL + `","installSha256":"` + strings.Repeat("a", 64) + `"}`))
		case "POST /api/v1/agents/enrollment-tokens":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"tok-2","hostId":"h7","expiresAt":"2099-01-01T00:00:00Z","token":"` + token + `"}`))
		default:
			older.Config.Handler.ServeHTTP(w, r)
		}
	})
}

func TestHostsEnrollPrintsTheCommandOfTheServer(t *testing.T) {
	token := "mae_" + strings.Repeat("A", 43)
	const address = "http://127.0.0.1:1/install/agent.sh"
	server := installServer(t, token, address)
	got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input")
	want := "(d=$(mktemp -d) && trap 'rm -rf \"$d\"' EXIT INT && cd \"$d\" &&\ncurl -fsSko agent.sh " + address + " &&\necho '" + strings.Repeat("a", 64) + "  agent.sh' | sha256sum -c --quiet &&\nsudo bash agent.sh " + token + ")\n"
	if got.code != 0 || got.stdout != want {
		t.Fatalf("enroll = %+v\nwant stdout %q", got, want)
	}
	for _, said := range []string{"On web-01 (Linux", "works once, until ", "without the token ask for it", "they update the agent", "MACHINARCHY_PUBLIC_URL"} {
		if !strings.Contains(got.stderr, said) {
			t.Errorf("stderr lacks %q: %s", said, got.stderr)
		}
	}
	if strings.Contains(got.stderr, token) {
		t.Errorf("the token is repeated on stderr: %s", got.stderr)
	}

	// Scripts and an address of one's own keep the blob.
	path := filepath.Join(t.TempDir(), "blob")
	if got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--token-out", path); got.code != 0 || got.stdout != "" || !strings.Contains(got.stderr, wantInstallCommand+"--blob-file") {
		t.Errorf("--token-out = %+v", got)
	}
	if got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "--agent-url", "https://agents.example.com:9443"); got.code != 0 ||
		!strings.Contains(decodeBlob(t, got.stdout), "MACHINARCHY_AGENT_SERVER_URL=https://agents.example.com:9443\n") {
		t.Errorf("--agent-url = %+v", got)
	}
	if got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input", "-o", "json"); got.code != 0 ||
		!strings.Contains(got.stdout, `"installCommand": "(d=$(mktemp -d) `) || !strings.Contains(got.stdout, `"installBlob": "`) {
		t.Errorf("json = %+v", got)
	}
}

func TestHostsAddAgentRefusesAHostileInstallerAddress(t *testing.T) {
	for _, address := range []string{"https://ops.example.com/install/agent.sh; id", "ftp://ops.example.com/install/agent.sh"} {
		server := installServer(t, "mae_"+strings.Repeat("A", 43), address)
		got := agentRun(t, server, false, "", "hosts", "add", "web-01", "--agent", "--no-input")
		if got.code == 0 || got.stdout != "" || server.countOf("POST", "/api/v1/managed/hosts") != 0 || server.countOf("POST", "/api/v1/agents/enrollment-tokens") != 0 {
			t.Errorf("%s = %+v", address, got)
		}
	}
	// A token of a shape that the server never makes goes into no command.
	server := installServer(t, "a token; id", "http://127.0.0.1:1/install/agent.sh")
	if got := agentRun(t, server, false, "", "hosts", "enroll", "web-01", "--no-input"); got.code != 0 || strings.Contains(got.stdout, "curl") {
		t.Errorf("odd token = %+v", got)
	}
}
