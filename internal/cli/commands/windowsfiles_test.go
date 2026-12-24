package commands_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// windowsFile saves content the way Windows programs do, with CRLF line ends
// and in a folder with a space in its name.
func windowsFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "My Files", name)
	if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.ReplaceAll(content, "\n", "\r\n")), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestKeyFileFromWindows(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	server := addServer(t, addScenario{stages: []string{"key"}})
	got := addRun(t, server, false, "", "hosts", "add", "web-01", "10.0.0.5", "--user", "deploy",
		"--key-file", windowsFile(t, "id key", string(pem.EncodeToMemory(block))), "--no-input")
	if got.code != 0 {
		t.Fatalf("result = %+v", got)
	}
	var sent map[string]any
	if err := json.Unmarshal([]byte(server.body(http.MethodPost, "/api/v1/secrets")), &sent); err != nil {
		t.Fatal(err)
	}
	for _, value := range sent {
		text, ok := value.(string)
		if !ok || !strings.Contains(text, "PRIVATE KEY") {
			continue
		}
		// This is how the server reads it.
		if _, err := ssh.ParsePrivateKey([]byte(text)); err != nil {
			t.Fatalf("the server cannot read the key: %v", err)
		}

		return
	}
	t.Fatal("no key was sent")
}

func TestDocumentFileFromWindows(t *testing.T) {
	server := configsServer(t)
	file := windowsFile(t, "message of the day.yaml", "apiVersion: machinarchy.io/config/v1\nitems: []\n")
	got := runAuth(t, authRun{config: twoCredentials(t, server)}, "configs", "create", "motd", "--file", file)
	writes := configWrites(server)
	if got.code != 0 || len(writes) != 1 || !strings.Contains(writes[0], `items: []`) {
		t.Fatalf("result = %+v, sent %q", got, writes)
	}
}

func TestImportFileFromWindows(t *testing.T) {
	for name, content := range map[string]string{"fleet.yaml": importYAMLFile, "ssh_config": "Host web-01\n  HostName 10.0.0.5\n  User deploy\n"} {
		var batches []batchBody
		got := addRun(t, importServer(t, &batches), false, "", "hosts", "import", windowsFile(t, name, content), "--access", "deploy", "--yes")
		if got.code != 0 || len(batches) != 2 {
			t.Fatalf("%s: result = %+v, sent %+v", name, got, batches)
		}
		if first := batches[1].Hosts[0]; strings.ContainsAny(first.Name, "\r\n") || first.Name == "" {
			t.Errorf("%s: first host = %+v", name, first)
		}
	}
}

func TestCAFileFromWindows(t *testing.T) {
	server := newAuthServer(t, true)
	pemText, err := os.ReadFile(writeServerCA(t, server))
	if err != nil {
		t.Fatal(err)
	}
	path := configPath(t)
	got := runAuth(t, authRun{stdin: testPassword + "\r\n", config: path}, "login", server.URL, "--name", "lab", "--email", testEmail,
		"--password-stdin", "--no-stay-signed-in", "--ca-file", windowsFile(t, "our ca.pem", string(pemText)))
	if got.code != 0 {
		t.Fatalf("login = %+v", got)
	}
	// The saved copy works as well.
	if got = runAuth(t, authRun{config: path}, "whoami"); got.code != 0 {
		t.Fatalf("whoami = %+v", got)
	}
}
