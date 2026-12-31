package bootstrap

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
)

// agentInstallServer is a runtime's API with the release in dir already loaded: the
// embedded checksums refuse a stand-in, and nothing else here depends on them.
func agentInstallServer(t *testing.T, change func(*bootconfig.Config)) (http.Handler, *executor.Release) {
	t.Helper()
	release := executortest.Release(t)
	cfg := bootconfig.Config{ListenAddr: "127.0.0.1:0", Environment: bootconfig.Development, APIDocsEnabled: true,
		SessionSigningKey: "install-operator-token-0123456789abcdef", EncryptionSecret: "install-encryption-secret-0123456789abcdef",
		Database: engineDatabase(t, bootconfig.SQLite), ExecutorDir: t.TempDir(),
		AgentGateway:   bootconfig.AgentGatewayConfig{On: true, URL: "https://ops.example.com:9443"}.WithDefaults(),
		BootstrapAdmin: bootconfig.BootstrapAdminConfig{Username: "admin", Email: "admin@example.test", Password: "install-owner-secret-phrase"}}
	change(&cfg)
	runtime, err := Open(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	runtime.release.once.Do(func() { runtime.release.release = release })
	server, err := runtime.NewAPIServer(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(t.Context()) })
	return server.Handler(), release
}

func ask(handler http.Handler, method, path, host, token, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Host = host
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}

func signIn(t *testing.T, handler http.Handler) string {
	t.Helper()
	var session struct {
		Token string `json:"token"`
	}
	answer := ask(handler, http.MethodPost, "/api/auth/login", "ops.example.com", "", `{"username":"admin","password":"install-owner-secret-phrase"}`)
	if err := json.Unmarshal(answer.Body.Bytes(), &session); err != nil || session.Token == "" {
		t.Fatalf("sign in: %d %s", answer.Code, answer.Body)
	}
	return session.Token
}

// The signed-in answer names the script and the checksum of exactly the bytes
// that a machine without a credential then gets (ADR-137 §2, §7).
func TestTheServerHandsOutTheAgent(t *testing.T) {
	handler, release := agentInstallServer(t, func(cfg *bootconfig.Config) {
		cfg.AgentGateway.PublicURL = "https://ops.example.com"
	})
	token := signIn(t, handler)
	for _, host := range []string{"ops.example.com", "localhost:8080"} {
		var key struct {
			PublicKey     string `json:"publicKey"`
			InstallURL    string `json:"installUrl"`
			InstallSHA256 string `json:"installSha256"`
		}
		answer := ask(handler, http.MethodGet, "/api/v1/agents/controller-key", host, token, "")
		if err := json.Unmarshal(answer.Body.Bytes(), &key); err != nil || answer.Code != http.StatusOK {
			t.Fatalf("%d %s", answer.Code, answer.Body)
		}
		// Somebody on the server itself signs in at localhost; the machine cannot.
		if key.InstallURL != "https://ops.example.com/install/agent.sh" {
			t.Errorf("installUrl %q for %s", key.InstallURL, host)
		}
		script := ask(handler, http.MethodGet, "/install/agent.sh", host, "", "")
		if script.Code != http.StatusOK || fmt.Sprintf("%x", sha256.Sum256(script.Body.Bytes())) != key.InstallSHA256 {
			t.Errorf("%s: %d, the script is not the one of installSha256 %s:\n%s", host, script.Code, key.InstallSHA256, script.Body)
		}
		if !strings.Contains(script.Body.String(), `SERVER_KEYS="`+key.PublicKey+`"`) || !strings.Contains(script.Body.String(), `SERVER_AGENT_URL="https://ops.example.com:9443"`) {
			t.Errorf("%s: the script lacks the key or the address:\n%s", host, script.Body)
		}
		for _, archive := range release.Archives() {
			if !strings.Contains(script.Body.String(), archive.SHA256+"  "+archive.Name) {
				t.Errorf("the script lacks the checksum of %s", archive.Name)
			}
			if got := ask(handler, http.MethodGet, "/install/"+archive.Name, host, "", ""); got.Code != http.StatusOK || got.Body.String() != string(archive.Data) {
				t.Errorf("%s: %d, %d bytes", archive.Name, got.Code, got.Body.Len())
			}
		}
	}
}

// Without MACHINARCHY_PUBLIC_URL only the origins are known, and one of them may
// be another site that is allowed to call the API. A machine would run its
// script as root (security review of 162, S2).
func TestAnotherSiteIsNeverTheOneOfTheInstaller(t *testing.T) {
	handler, _ := agentInstallServer(t, func(cfg *bootconfig.Config) {
		cfg.Environment = bootconfig.Production
		cfg.HTTP.CORSAllowedOrigins = []string{"https://portal.partner.example", "https://ops.example.com"}
	})
	token := signIn(t, handler)
	for host, want := range map[string]string{
		"ops.example.com":     "https://ops.example.com",
		"evil.example.net":    "",
		"10.0.0.5:8080":       "",
		"machinarchy.example": "",
	} {
		script := ask(handler, http.MethodGet, "/install/agent.sh", host, "", "")
		key := ask(handler, http.MethodGet, "/api/v1/agents/controller-key", host, token, "")
		if want == "" {
			if script.Code != http.StatusNotFound || strings.Contains(key.Body.String(), "install") {
				t.Errorf("asked at %s: %d %s\n%s", host, script.Code, key.Body, script.Body)
			}
			continue
		}
		if !strings.Contains(script.Body.String(), `SERVER_BASE="`+want+`"`) || !strings.Contains(key.Body.String(), `"installUrl":"`+want+`/install/agent.sh"`) {
			t.Errorf("asked at %s: %s\n%s", host, key.Body, script.Body)
		}
	}
}

func TestNoAgentIsHandedOutWithoutAgentsOrARelease(t *testing.T) {
	for name, change := range map[string]func(*bootconfig.Config){
		"agents off": func(cfg *bootconfig.Config) { cfg.AgentGateway = bootconfig.AgentGatewayConfig{} },
		"no release": func(cfg *bootconfig.Config) { cfg.ExecutorDir = "" },
	} {
		handler, release := agentInstallServer(t, change)
		for _, path := range []string{"/install/agent.sh", "/install/" + release.Archives()[0].Name} {
			if got := ask(handler, http.MethodGet, path, "ops.example.com", "", ""); got.Code != http.StatusNotFound {
				t.Errorf("%s: GET %s = %d, want 404", name, path, got.Code)
			}
		}
		if answer := ask(handler, http.MethodGet, "/api/v1/agents/controller-key", "ops.example.com", signIn(t, handler), "").Body.String(); strings.Contains(answer, "install") {
			t.Errorf("%s: %s", name, answer)
		}
	}
}

// ADR-135 §3: nobody can put another file into the folder of the image.
func TestAnAPIServerRefusesAnotherAgentRelease(t *testing.T) {
	cfg := bootconfig.AgentGatewayConfig{On: true}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "install.sh"), []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := (&Runtime{executorDir: dir}).agentFiles(cfg); err == nil || !strings.Contains(err.Error(), "install.sh") {
		t.Errorf("another installer was taken: %v", err)
	}
}
