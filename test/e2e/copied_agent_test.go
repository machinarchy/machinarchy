package e2e

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A machine that is copied with its agent: the server notices two machines
// with one identity, gives neither of them work and says so on the host, and
// both agents go on until one machine joins again (ADR-134 §1 to §3, §5).
func TestACopiedAgentIsNoticedAndGetsNoWork(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	t.Parallel()
	monolith, agentBinary := builtBinaries(t)
	f := startOneAgentHost(t, monolith)
	work, client, host, hostname, tokenFile, ready, agentEnv := f.work, f.client, f.host, f.hostname, f.tokenFile, f.ready, f.agentEnv
	state := filepath.Join(work, "agent", "state.json")
	original := start(t, agentBinary, agentEnv(state), filepath.Join(work, "agent.log"))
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
			original.dump(t) // the one that runs last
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

	// The right machine joins again with a new key: the identity both used is
	// revoked, so the copy stops by itself (ADR-134 §3, §5).
	_ = original.stop(t)
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(tokenFile, []byte(hostToken(t, client, host, hostname)), 0o600); err != nil {
		t.Fatal(err)
	}
	original = start(t, agentBinary, agentEnv(state), filepath.Join(work, "agent-again.log"))
	mustStop(t, clone, "the copy")
	waitFor(t, 30*time.Second, "the right machine to be ready", func() bool { reason, _ := ready(); return reason == "AgentConnected" })

	// An agent that is gone: the host says so within twenty seconds after its
	// lease of twelve seconds ended, and is ready soon after the agent is back.
	_ = original.stop(t)
	began = time.Now()
	waitFor(t, 32*time.Second, "the host of the stopped agent to say so", func() bool { reason, _ := ready(); return reason == "AgentDisconnected" })
	t.Logf("called gone %s after the agent stopped", time.Since(began).Round(time.Second))
	began = time.Now()
	original = start(t, agentBinary, agentEnv(state), filepath.Join(work, "agent-back.log"))
	waitFor(t, 15*time.Second, "the host to be ready again", func() bool { reason, _ := ready(); return reason == "AgentConnected" })
	t.Logf("ready %s after the agent started again", time.Since(began).Round(time.Second))

	// A removed host ends the identity of its agent.
	var view struct {
		Metadata struct {
			Revision uint64 `json:"revision"`
		} `json:"metadata"`
	}
	if status := client.do(t, http.MethodGet, "/api/v1/managed/hosts/"+host, nil, &view); status != http.StatusOK {
		t.Fatalf("read the host: %d", status)
	}
	if status := client.do(t, http.MethodDelete, fmt.Sprintf("/api/v1/managed/hosts/%s?revision=%d", host, view.Metadata.Revision), nil, nil); status != http.StatusNoContent {
		t.Fatalf("remove the host: %d", status)
	}
	mustStop(t, original, "the agent of the removed host")
}

// oneAgentHost is a server with an agent gateway and one host that waits for
// its agent: a lease of twelve seconds, renewed every five.
type oneAgentHost struct {
	work, host, hostname, tokenFile string
	database                        []string
	client                          *api
	// agentEnv is the environment of an agent that keeps its identity in state.
	agentEnv func(state string) []string
	// ready is the reason and message of the host's Ready condition.
	ready func() (reason, message string)
}

func startOneAgentHost(t *testing.T, monolith string) oneAgentHost {
	t.Helper()
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatal(err)
	}
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		t.Fatal(err)
	}
	port, grpcPort := freePort(t), freePort(t)
	database := databaseEnv(t, work)
	server := start(t, monolith, append([]string{
		"MACHINARCHY_ENVIRONMENT=development",
		fmt.Sprintf("MACHINARCHY_LISTEN_ADDR=127.0.0.1:%d", port),
		fmt.Sprintf("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=127.0.0.1:%d", grpcPort),
		"MACHINARCHY_AGENT_GATEWAY_ENABLED=true",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT=true",
		"MACHINARCHY_OPERATOR_TOKEN=" + randomText(t, 24),
		"MACHINARCHY_ENCRYPTION_SECRET=" + randomText(t, 24),
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=e2e-owner-secret-phrase",
		"MACHINARCHY_AGENT_GATEWAY_SIGNING_KEY_FILE=" + secretFile(t, work, "signing.key", base64.StdEncoding.EncodeToString(seed)),
		"MACHINARCHY_AGENT_GATEWAY_LEASE_TTL=12s",
		"MACHINARCHY_AGENT_GATEWAY_HEARTBEAT=5s",
	}, database...), filepath.Join(work, "server.log"))
	client := &api{base: fmt.Sprintf("http://127.0.0.1:%d", port)}
	t.Cleanup(func() {
		if t.Failed() {
			server.dump(t)
		}
	})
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
	return oneAgentHost{work: work, host: host, hostname: hostname, tokenFile: tokenFile, database: database,
		client: client, agentEnv: agentEnv, ready: ready}
}

// mustStop waits for an agent whose identity was revoked: it exits with 78.
func mustStop(t *testing.T, p *process, what string) {
	t.Helper()
	began := time.Now()
	select {
	case <-p.exited:
	case <-time.After(45 * time.Second):
		t.Fatalf("%s did not stop", what)
	}
	var exit *exec.ExitError
	if !errors.As(p.err, &exit) || exit.ExitCode() != 78 {
		t.Fatalf("%s exited with %v, want status 78", what, p.err)
	}
	t.Logf("%s stopped after %s", what, time.Since(began).Round(time.Second))
}
