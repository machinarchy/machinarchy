package e2e

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
)

// ADR-075: system.facts gives the same result over SSH and through the agent,
// from one build of the executor. The SSH Host is this machine, and ephemeral
// mode runs on Linux only.
func TestSystemFactsAreTheSameOverSSHAndAgent(t *testing.T) {
	if testing.Short() {
		t.Skip("end-to-end test")
	}
	if runtime.GOOS != "linux" || (runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64") {
		t.Skip("ephemeral mode needs Linux amd64 or arm64")
	}
	t.Parallel()
	_, agentBinary := builtBinaries(t)
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatal(err)
	}

	// The server accepts only the builds it pins, so this one pins the agent
	// built here and uploads that very file to the SSH Host.
	data, err := os.ReadFile(agentBinary)
	if err != nil {
		t.Fatal(err)
	}
	executors := filepath.Join(work, "executors")
	if err := os.Mkdir(executors, 0o700); err != nil {
		t.Fatal(err)
	}
	checksums := ""
	for _, arch := range []string{"amd64", "arm64"} {
		name := "machinarchy-agent_v0.12.0_linux_" + arch
		secretFile(t, executors, name, string(data))
		checksums += fmt.Sprintf("%x  %s\n", sha256.Sum256(data), name)
	}
	overlay, err := json.Marshal(map[string]any{"Replace": map[string]string{
		filepath.Join(root, "internal", "hostaccess", "executor", "checksums.txt"): secretFile(t, work, "checksums.txt", checksums)}})
	if err != nil {
		t.Fatal(err)
	}
	monolith := filepath.Join(work, "machinarchy-monolith")
	if err := goBuild(root, "build", "-overlay="+secretFile(t, work, "overlay.json", string(overlay)), "-o", monolith, "./cmd/monolith"); err != nil {
		t.Fatal(err)
	}

	server := sshtest.Start(t, sshtest.Options{Password: "ssh-password", ExecStreams: sshtest.ShellExec("", t.TempDir())})
	port, grpcPort := freePort(t), freePort(t)
	env := append([]string{
		"MACHINARCHY_ENVIRONMENT=development",
		fmt.Sprintf("MACHINARCHY_LISTEN_ADDR=127.0.0.1:%d", port),
		fmt.Sprintf("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=127.0.0.1:%d", grpcPort),
		"MACHINARCHY_AGENT_GATEWAY_ENABLED=true",
		"MACHINARCHY_AGENT_GATEWAY_GRPC_PLAINTEXT=true",
		"MACHINARCHY_OPERATOR_TOKEN=" + randomText(t, 24),
		"MACHINARCHY_ENCRYPTION_SECRET=" + randomText(t, 24),
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=e2e-owner-secret-phrase",
		"MACHINARCHY_EXECUTOR_DIR=" + executors,
		"MACHINARCHY_SSH_ALLOW_LOOPBACK=true",
		fmt.Sprintf("MACHINARCHY_SSH_ALLOWED_PORTS=%d", server.Port),
	}, databaseEnv(t, work)...)
	process := start(t, monolith, env, filepath.Join(work, "server.log"))
	defer func() {
		if t.Failed() {
			process.dump(t)
		}
	}()
	client := &api{base: fmt.Sprintf("http://127.0.0.1:%d", port)}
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
	overAgent := agentHost(t, client, agentProfile(t, client), "over-agent")
	agent := start(t, agentBinary, []string{
		"MACHINARCHY_ENVIRONMENT=development",
		fmt.Sprintf("MACHINARCHY_AGENT_SERVER_URL=http://127.0.0.1:%d", grpcPort),
		"MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=" + key.PublicKey,
		"MACHINARCHY_AGENT_ENROLLMENT_TOKEN_FILE=" + secretFile(t, work, "agent.token", hostToken(t, client, overAgent, hostname)),
		"MACHINARCHY_AGENT_STATE_FILE=" + filepath.Join(work, "agent", "state.json"),
	}, filepath.Join(work, "agent.log"))
	defer func() {
		if t.Failed() {
			agent.dump(t)
		}
	}()
	waitFor(t, 30*time.Second, "agent enrolment", func() bool {
		var agents agentList
		return client.do(t, http.MethodGet, "/api/v1/agents", nil, &agents) == http.StatusOK && len(agents.Items) == 1 && agents.Items[0].Connected
	})

	var secret struct {
		ID             string `json:"id"`
		CurrentVersion uint64 `json:"currentVersion"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/secrets", map[string]any{"name": "ssh", "purpose": "ssh-credential", "value": "ssh-password"}, &secret); status != http.StatusCreated {
		t.Fatalf("create secret: %d", status)
	}
	var profile struct {
		ID string `json:"id"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/managed/access-profiles", map[string]any{"name": "ssh", "spec": map[string]any{
		"connectorKind": "ssh", "username": "deploy", "authenticationMethod": "password", "enabled": true,
		"credential": map[string]any{"id": secret.ID, "version": secret.CurrentVersion}}}, &profile); status != http.StatusCreated {
		t.Fatalf("create SSH Access Profile: %d", status)
	}
	var host struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/managed/hosts", map[string]any{"name": "over-ssh", "spec": map[string]any{
		"accessProfileId": profile.ID, "accessTarget": map[string]any{"endpoint": server.Addr(), "trust": []string{server.Fingerprint}}}}, &host); status != http.StatusCreated {
		t.Fatalf("create SSH host: %d", status)
	}

	op := runCapability(t, client, "system.facts", host.Metadata.ID, overAgent)
	facts := func(hostID string) agentv1.SystemFacts {
		state, output, errorClass := op.target(hostID)
		var reported agentv1.SystemFacts
		if state != "Succeeded" || json.Unmarshal([]byte(output), &reported) != nil {
			t.Fatalf("facts of %s: %s %s %q", hostID, state, errorClass, output)
		}
		return reported
	}
	ssh, resident := facts(host.Metadata.ID), facts(overAgent)
	// What changes between two collections, and how the process was started.
	for _, reported := range []*agentv1.SystemFacts{&ssh, &resident} {
		reported.CollectedAt, reported.UptimeSeconds, reported.Memory, reported.RootFS, reported.Disks = time.Time{}, nil, nil, nil, nil
		reported.Agent = agentv1.AgentRuntimeInfo{}
	}
	one, err := json.Marshal(ssh)
	if err != nil {
		t.Fatal(err)
	}
	other, err := json.Marshal(resident)
	if err != nil {
		t.Fatal(err)
	}
	if string(one) != string(other) || ssh.Hostname == "" || ssh.LogicalCPUs < 1 {
		t.Fatalf("facts differ:\nssh:   %s\nagent: %s", one, other)
	}
}
