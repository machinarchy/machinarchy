package e2e

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A machine that is copied with its agent: the server notices two machines
// with one identity, gives neither of them work and says so on the host, and
// both agents go on (ADR-134 §1, §2).
func TestACopiedAgentIsNoticedAndGetsNoWork(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	t.Parallel()
	monolith, agentBinary := builtBinaries(t)
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	port, grpcPort := freePort(t), freePort(t)
	server := start(t, monolith, append([]string{
		"MACHINARCHY_ENVIRONMENT=development",
		fmt.Sprintf("MACHINARCHY_LISTEN_ADDR=127.0.0.1:%d", port),
		fmt.Sprintf("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=127.0.0.1:%d", grpcPort),
		"MACHINARCHY_AGENT_GATEWAY_ENABLED=true",
		"MACHINARCHY_OPERATOR_TOKEN=" + randomText(t, 24),
		"MACHINARCHY_ENCRYPTION_SECRET=" + randomText(t, 24),
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=e2e-owner-secret-phrase",
		"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE=" + secretFile(t, work, "signing.key", base64.StdEncoding.EncodeToString(seed)),
		"MACHINARCHY_AGENT_GATEWAY_LEASE_TTL=12s",
		"MACHINARCHY_AGENT_GATEWAY_HEARTBEAT=5s",
	}, databaseEnv(t, work)...), filepath.Join(work, "server.log"))
	client := &api{base: fmt.Sprintf("http://127.0.0.1:%d", port)}
	defer func() {
		if t.Failed() {
			server.dump(t)
		}
	}()
	waitFor(t, 30*time.Second, "machinarchy readiness", func() bool {
		var ready map[string]any
		return client.do(t, http.MethodGet, "/healthz/ready", nil, &ready) == http.StatusOK
	})
	var login struct {
		Token string `json:"token"`
	}
	if status := client.do(t, http.MethodPost, "/api/auth/login", map[string]string{"username": "admin", "password": "e2e-owner-secret-phrase"}, &login); status != http.StatusOK {
		t.Fatalf("login status %d", status)
	}
	client.token = login.Token
	var key struct {
		PublicKey string `json:"publicKey"`
	}
	if status := client.do(t, http.MethodGet, "/api/v1/agents/controller-key", nil, &key); status != http.StatusOK {
		t.Fatalf("controller key: %d", status)
	}
	hostname, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	host := agentHost(t, client, agentProfile(t, client), "web-01")
	tokenFile := secretFile(t, work, "agent.token", hostToken(t, client, host, hostname))
	agentEnv := func(state string) []string {
		return []string{
			"MACHINARCHY_ENVIRONMENT=development",
			fmt.Sprintf("MACHINARCHY_AGENT_SERVER_URL=http://127.0.0.1:%d", grpcPort),
			"MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=" + key.PublicKey,
			"MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE=" + tokenFile,
			"MACHINARCHY_AGENT_STATE_FILE=" + state,
		}
	}
	state := filepath.Join(work, "agent", "state.json")
	original := start(t, agentBinary, agentEnv(state), filepath.Join(work, "agent.log"))
	ready := func() (reason, message string) {
		var view struct {
			Status struct {
				Conditions []struct {
					Type, Reason, Message string
				} `json:"conditions"`
			} `json:"status"`
		}
		if client.do(t, http.MethodGet, "/api/v1/managed/hosts/"+host, nil, &view) != http.StatusOK {
			return "", ""
		}
		for _, c := range view.Status.Conditions {
			if c.Type == "Ready" {
				return c.Reason, c.Message
			}
		}
		return "", ""
	}
	waitFor(t, 30*time.Second, "the host to be ready", func() bool { reason, _ := ready(); return reason == "AgentConnected" })

	raw, err := os.ReadFile(state) // #nosec G304 -- the test's own file
	if err != nil {
		t.Fatal(err)
	}
	copyState := filepath.Join(work, "copy", "state.json")
	if err := os.MkdirAll(filepath.Dir(copyState), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(copyState, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	clone := start(t, agentBinary, agentEnv(copyState), filepath.Join(work, "copy.log"))
	defer func() {
		if t.Failed() {
			original.dump(t)
			clone.dump(t)
		}
	}()
	var message string
	waitFor(t, time.Minute, "the copy to be noticed", func() bool {
		var reason string
		reason, message = ready()
		return reason == "AgentOnTwoMachines"
	})
	t.Logf("noticed after %s: %s", time.Since(began).Round(time.Second), message)

	var refused struct {
		Code  string `json:"code"`
		Error string `json:"error"`
	}
	status := client.do(t, http.MethodPost, "/api/v1/managed/operations",
		map[string]any{"hostIds": []string{host}, "task": map[string]any{"name": "runtime.info", "timeoutSeconds": 20}}, &refused)
	if status != http.StatusConflict || refused.Code != "agent_on_two_machines" {
		t.Fatalf("a run for the copied host = %d %+v", status, refused)
	}
	for _, p := range []*process{original, clone} {
		select {
		case <-p.exited:
			t.Fatalf("an agent stopped: %v", p.err)
		default:
		}
	}
}
