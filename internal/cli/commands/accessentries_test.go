package commands_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const testPrivateKey = "-----BEGIN OPENSSH PRIVATE KEY-----\nSUPERSECRETKEYBODY\n-----END OPENSSH PRIVATE KEY-----\n"

// accessEntriesServer answers the routes of the `access` commands. When
// failProfile is set, creating an Access Profile is refused.
func accessEntriesServer(t *testing.T, failProfile bool) *apiServer {
	t.Helper()
	routes := map[string]string{
		"GET /api/v1/managed/access-profiles":        `{"items":[{"id":"prof-1","name":"agents","currentRevision":1},{"id":"prof-2","name":"deploy","currentRevision":2}]}`,
		"GET /api/v1/managed/access-profiles/prof-1": `{"id":"prof-1","name":"agents","currentRevision":1,"spec":{"connectorKind":"agent"}}`,
		"GET /api/v1/managed/access-profiles/prof-2": `{"id":"prof-2","name":"deploy","description":"CI","currentRevision":2,` +
			`"spec":{"connectorKind":"ssh","username":"deploy","authenticationMethod":"private-key","hostKeyPolicy":"approve","credential":{"id":"sec-1","version":1}},"publicKey":"ssh-ed25519 AAAAC3 deploy","fingerprint":"SHA256:abc"}`,
		"GET /api/v1/managed/hosts": `{"items":[{"metadata":{"id":"h1","name":"web-01","revision":1},"spec":{"accessProfileId":"prof-2"},"status":{}},` +
			`{"metadata":{"id":"h2","name":"web-02","revision":1},"spec":{"accessProfileId":"prof-2"},"status":{}}]}`,
		"POST /api/v1/secrets":                          `{"id":"sec-9","name":"x","currentVersion":1}`,
		"DELETE /api/v1/secrets/sec-9":                  ``,
		"POST /api/v1/managed/access-profiles":          `{"id":"prof-9","name":"new","currentRevision":1}`,
		"DELETE /api/v1/managed/access-profiles/prof-2": ``,
	}

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		key := r.Method + " " + r.URL.Path
		if failProfile && key == "POST /api/v1/managed/access-profiles" {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"error":"name taken","code":"conflict"}`))

			return
		}
		body, ok := routes[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))

			return
		}
		if body == "" {
			w.WriteHeader(http.StatusNoContent)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
		}
		_, _ = w.Write([]byte(body))
	})
}

func (s *apiServer) saw(method, path string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.requests {
		if r.Method == method && r.Path == path {
			return true
		}
	}

	return false
}

func (s *apiServer) body(method, path string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range s.requests {
		if r.Method == method && r.Path == path {
			return string(r.Body)
		}
	}

	return ""
}

func writeKey(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "id_test")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestAccessListAndShow(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")

	list := execute(t, nil, "", "--config", config, "access")
	if list.code != 0 || !strings.Contains(list.stdout, "ssh-key") || !strings.Contains(list.stdout, "deploy") ||
		!strings.Contains(list.stdout, "agent") || !strings.Contains(list.stdout, "2") {
		t.Fatalf("list = %+v", list)
	}

	show := execute(t, nil, "", "--config", config, "access", "show", "deploy")
	for _, want := range []string{"ssh with a key", "deploy", "ask me to approve each host key", "web-01, web-02", "never shown", "ssh-ed25519 AAAAC3 deploy", "SHA256:abc", "signed in as deploy"} {
		if !strings.Contains(show.stdout, want) {
			t.Fatalf("show lacks %q: %+v", want, show)
		}
	}
	if strings.Contains(show.stdout, "sec-1") {
		t.Fatalf("show printed the secret reference: %q", show.stdout)
	}
	if missing := execute(t, nil, "", "--config", config, "access", "show", "nope"); missing.code != clierr.ExitNotFound {
		t.Fatalf("show unknown = %+v", missing)
	}
	// An entry whose key the server did not make has nothing to show.
	if agents := execute(t, nil, "", "--config", config, "access", "show", "agents"); agents.code != 0 || strings.Contains(agents.stdout, "Public key") {
		t.Fatalf("show agents = %+v", agents)
	}
	if doc := execute(t, nil, "", "--config", config, "access", "show", "deploy", "-o", "json"); doc.code != 0 ||
		!strings.Contains(doc.stdout, `"hostNames"`) || !strings.Contains(doc.stdout, `"publicKey": "ssh-ed25519 AAAAC3 deploy"`) || strings.Contains(doc.stdout, "sec-1") {
		t.Fatalf("show -o json = %+v", doc)
	}
}

// A server that returns credential material in an access entry must not make
// `access show` print it in any format: the output is built from a fixed set
// of fields, not from the raw response.
func TestAccessShowNeverEchoesCredentialFields(t *testing.T) {
	const leak = "LEAKEDCREDENTIAL"
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/managed/access-profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"prof-2","name":"deploy","currentRevision":2}]}`))
		case "/api/v1/managed/access-profiles/prof-2":
			_, _ = w.Write([]byte(`{"id":"prof-2","name":"deploy","currentRevision":2,"password":"` + leak + `","privateKey":"` + leak + `",` +
				`"spec":{"connectorKind":"ssh","username":"deploy","authenticationMethod":"password","hostKeyPolicy":"approve",` +
				`"password":"` + leak + `","token":"` + leak + `","credential":{"id":"sec-1","version":1,"value":"` + leak + `"}}}`))
		default:
			_, _ = w.Write([]byte(`{"items":[]}`))
		}
	})
	config := writeConfig(t, server.URL, "tok")

	for _, args := range [][]string{
		{"access", "show", "deploy"},
		{"access", "show", "deploy", "-o", "json"},
		{"access", "show", "deploy", "-o", "yaml"},
		{"access"},
		{"access", "-o", "json"},
	} {
		got := execute(t, nil, "", append([]string{"--config", config}, args...)...)
		if got.code != 0 {
			t.Fatalf("%v = %+v", args, got)
		}
		if strings.Contains(got.stdout+got.stderr, leak) || strings.Contains(got.stdout+got.stderr, "sec-1") {
			t.Fatalf("%v printed credential material: %+v", args, got)
		}
	}
}

func TestAccessAddKeyNeverPrintsTheKey(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")
	key := writeKey(t, testPrivateKey)

	got := execute(t, nil, "", "--config", config, "access", "add", "deploy-key", "--how", "ssh-key", "--user", "deploy", "--key-file", key)
	if got.code != 0 || !strings.Contains(got.stdout, "added") {
		t.Fatalf("add = %+v", got)
	}
	if strings.Contains(got.stdout+got.stderr, "SUPERSECRETKEYBODY") {
		t.Fatalf("the key was printed: %+v", got)
	}
	if !strings.Contains(server.body(http.MethodPost, "/api/v1/secrets"), "SUPERSECRETKEYBODY") {
		t.Fatal("the key did not reach the secret store")
	}
	profile := server.body(http.MethodPost, "/api/v1/managed/access-profiles")
	for _, want := range []string{`"private-key"`, `"approve"`, `"sec-9"`, `"deploy"`} {
		if !strings.Contains(profile, want) {
			t.Fatalf("profile body lacks %s: %s", want, profile)
		}
	}
	if strings.Contains(profile, "SUPERSECRETKEYBODY") {
		t.Fatalf("the key is in the profile body: %s", profile)
	}
}

func TestAccessAddPasswordFromStdin(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "hunter2\n", "--config", config, "access", "add", "lab", "--how", "ssh-password", "--user", "ops",
		"--password-stdin", "--host-key-policy", "pinned")
	profile := server.body(http.MethodPost, "/api/v1/managed/access-profiles")
	if got.code != 0 || !strings.Contains(profile, `"password"`) || !strings.Contains(profile, `"pinned"`) ||
		!strings.Contains(server.body(http.MethodPost, "/api/v1/secrets"), "hunter2") || strings.Contains(got.stdout+got.stderr, "hunter2") {
		t.Fatalf("add = %+v, profile %s", got, profile)
	}
}

func TestAccessAddAgent(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "access", "add", "agents", "--how", "agent")
	if got.code != 0 || !strings.Contains(server.body(http.MethodPost, "/api/v1/managed/access-profiles"), `"agent"`) ||
		server.saw(http.MethodPost, "/api/v1/secrets") {
		t.Fatalf("add agent = %+v", got)
	}
}

func TestAccessAddRefusals(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")
	key := writeKey(t, testPrivateKey)
	pub := writeKey(t, "ssh-ed25519 AAAA user@host\n")

	cases := map[string][]string{
		"no terminal and no --how":           {"access", "add", "x"},
		"agent with a user":                  {"access", "add", "x", "--how", "agent", "--user", "root"},
		"tofu with a password":               {"access", "add", "x", "--how", "ssh-password", "--user", "u", "--password-stdin", "--host-key-policy", "tofu"},
		"public key file":                    {"access", "add", "x", "--how", "ssh-key", "--user", "u", "--key-file", pub},
		"key file with a password entry":     {"access", "add", "x", "--how", "ssh-password", "--user", "u", "--key-file", key},
		"unknown --how":                      {"access", "add", "x", "--how", "carrier-pigeon"},
		"ssh without a user and no terminal": {"access", "add", "x", "--how", "ssh-key", "--key-file", key},
		"ssh key without a key file":         {"access", "add", "x", "--how", "ssh-key", "--user", "u"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			got := execute(t, nil, "", append([]string{"--config", config}, args...)...)
			if got.code != clierr.ExitUsage {
				t.Fatalf("exit = %d, want usage: %+v", got.code, got)
			}
		})
	}
	if server.saw(http.MethodPost, "/api/v1/secrets") || server.saw(http.MethodPost, "/api/v1/managed/access-profiles") {
		t.Fatal("a refused add reached the server")
	}
}

func TestAccessAddRetiresTheSecretWhenTheEntryFails(t *testing.T) {
	server := accessEntriesServer(t, true)
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "pw\n", "--config", config, "access", "add", "lab", "--how", "ssh-password", "--user", "ops", "--password-stdin")
	if got.code == 0 || !server.saw(http.MethodDelete, "/api/v1/secrets/sec-9") {
		t.Fatalf("add = %+v; the stored credential was not retired", got)
	}
}

func TestAccessRemoveNeedsTheTypedName(t *testing.T) {
	server := accessEntriesServer(t, false)
	config := writeConfig(t, server.URL, "tok")

	if got := execute(t, nil, "", "--config", config, "access", "remove", "deploy", "--yes"); got.code != clierr.ExitUsage ||
		server.saw(http.MethodDelete, "/api/v1/managed/access-profiles/prof-2") {
		t.Fatalf("--yes alone = %+v", got)
	}
	got := execute(t, nil, "", "--config", config, "access", "remove", "deploy", "--confirm", "deploy")
	if got.code != 0 || !server.saw(http.MethodDelete, "/api/v1/managed/access-profiles/prof-2") ||
		!strings.Contains(got.stdout, "secret list") {
		t.Fatalf("remove = %+v", got)
	}
}

const generatedPublicKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIGeneratedGeneratedGeneratedGeneratedGene machinarchy-sec-9"

// TestAccessAddGenerateKey: the server makes the key, so the CLI posts no
// secret and no credential, prints only the public half with the install
// command, and refuses flags that name another credential (ADR-108).
func TestAccessAddGenerateKey(t *testing.T) {
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v1/managed/access-profiles":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"id":"prof-9","name":"deploy","currentRevision":1,"publicKey":"` + generatedPublicKey + `","fingerprint":"SHA256:abc"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
	config := writeConfig(t, server.URL, "tok")

	got := execute(t, nil, "", "--config", config, "access", "add", "deploy", "--how", "ssh-key", "--user", "deploy", "--generate-key")
	if got.code != 0 {
		t.Fatalf("add --generate-key = %+v", got)
	}
	for _, want := range []string{generatedPublicKey, "SHA256:abc", "authorized_keys", "umask 077"} {
		if !strings.Contains(got.stdout, want) {
			t.Fatalf("output lacks %q: %q", want, got.stdout)
		}
	}
	if server.saw("POST", "/api/v1/secrets") {
		t.Fatal("the CLI uploaded a secret for a generated key")
	}
	body := server.body("POST", "/api/v1/managed/access-profiles")
	if !strings.Contains(body, `"generateKey":true`) || strings.Contains(body, "credential") {
		t.Fatalf("profile body = %s", body)
	}

	for _, flags := range [][]string{
		{"--how", "ssh-key", "--key-file", writeKey(t, testPrivateKey)},
		{"--how", "ssh-key", "--password-stdin"},
		{"--how", "ssh-password"},
		{"--how", "agent"},
	} {
		args := append([]string{"--config", config, "access", "add", "other", "--user", "u", "--generate-key"}, flags...)
		if bad := execute(t, nil, "", args...); bad.code != clierr.ExitUsage {
			t.Fatalf("add %v = %+v", flags, bad)
		}
	}
}

// TestAccessRotateGenerateKey: a new key is a new version and the entry does
// not move until the owner pins it.
func TestAccessRotateGenerateKey(t *testing.T) {
	rotate := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/access-profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"prof-2","name":"deploy","currentRevision":2}]}`))
		case "GET /api/v1/managed/access-profiles/prof-2":
			_, _ = w.Write([]byte(`{"id":"prof-2","name":"deploy","currentRevision":2,"spec":{"connectorKind":"ssh","username":"deploy","credential":{"id":"sec-1","version":1}}}`))
		case "POST /api/v1/managed/access-profiles/prof-2/rotate-credential":
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"profileId":"prof-2","secretVersion":2,"publicKey":"` + generatedPublicKey + `","fingerprint":"SHA256:def"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
	config := writeConfig(t, rotate.URL, "tok")

	got := execute(t, nil, "", "--config", config, "access", "rotate", "deploy", "--generate-key")
	if got.code != 0 {
		t.Fatalf("rotate --generate-key = %+v", got)
	}
	for _, want := range []string{"version 2", "still uses its old key", generatedPublicKey, "access rotate deploy --version 2"} {
		if !strings.Contains(got.stdout, want) {
			t.Fatalf("output lacks %q: %q", want, got.stdout)
		}
	}
	body := rotate.body("POST", "/api/v1/managed/access-profiles/prof-2/rotate-credential")
	if !strings.Contains(body, `"generateKey":true`) || !strings.Contains(body, `"expectedRevision":2`) {
		t.Fatalf("rotate body = %s", body)
	}
	if bad := execute(t, nil, "", "--config", config, "access", "rotate", "deploy", "--generate-key", "--version", "1"); bad.code != clierr.ExitUsage {
		t.Fatalf("--generate-key with --version = %+v", bad)
	}
}
