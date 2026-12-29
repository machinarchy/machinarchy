package e2e

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base32"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	natsbus "github.com/machinarchy/machinarchy/internal/broker/nats"
	"github.com/machinarchy/machinarchy/internal/broker/nats/natstest"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/service"
)

// rootExecutorHost is one systemd container with sshd and the agent's files.
type rootExecutorHost struct{ id string }

func docker(t *testing.T, arguments ...string) string {
	t.Helper()
	output, err := exec.Command("docker", arguments...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(arguments, " "), err, output)
	}
	return strings.TrimSpace(string(output))
}

func (h rootExecutorHost) sh(t *testing.T, script string) string {
	t.Helper()
	return docker(t, "exec", h.id, "sh", "-ec", script)
}

func startRootExecutorHost(t *testing.T, image string) rootExecutorHost {
	t.Helper()
	// systemd as PID 1 needs a privileged container.
	h := rootExecutorHost{docker(t, "run", "-d", "--privileged", "--tmpfs", "/run", "--tmpfs", "/run/lock",
		"--add-host", "host.docker.internal:host-gateway", "-p", "127.0.0.1::22", image)}
	t.Cleanup(func() { docker(t, "rm", "-f", "-v", h.id) })
	waitFor(t, 60*time.Second, "systemd in the container", func() bool {
		return exec.Command("docker", "exec", h.id, "systemctl", "is-active", "--quiet", "multi-user.target").Run() == nil
	})
	return h
}

// install puts the root executor on the host with the agent's own installer.
func (h rootExecutorHost) install(t *testing.T, hostID, controllerKey string) {
	t.Helper()
	h.sh(t, fmt.Sprintf("/opt/agent/scripts/install-systemd.sh --binary /opt/agent/machinarchy-agent --privileged --host-id %s --controller-key %s",
		hostID, controllerKey))
}

// ADR-075 §4 against real systemd services: a privileged task writes a
// root-owned file on an SSH host and on an agent host, and each refusal has its
// reason. It runs privileged containers, so it is off unless asked for with
// MACHINARCHY_E2E_ROOT_EXECUTOR=1. Tried on Docker Desktop for macOS only.
func TestPrivilegedTaskThroughTheRootExecutorService(t *testing.T) {
	if os.Getenv("MACHINARCHY_E2E_ROOT_EXECUTOR") != "1" {
		t.Skip("set MACHINARCHY_E2E_ROOT_EXECUTOR=1 to run the systemd containers")
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	agentDir := agentSource(t)
	work := t.TempDir()
	if err := os.Chmod(work, 0o700); err != nil {
		t.Fatal(err)
	}

	// The Linux agent, in the image and as the executor the server pins.
	contextDir := filepath.Join(work, "image")
	if err := os.CopyFS(filepath.Join(contextDir, "scripts"), os.DirFS(filepath.Join(agentDir, "scripts"))); err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(contextDir, "deployments", "systemd"), os.DirFS(filepath.Join(agentDir, "deployments", "systemd"))); err != nil {
		t.Fatal(err)
	}
	agentBinary := filepath.Join(contextDir, "machinarchy-agent")
	build := exec.Command("go", "build", "-o", agentBinary, "./cmd/machinarchy-agent")
	build.Dir, build.Env = agentDir, append(os.Environ(), "CGO_ENABLED=0", "GOOS=linux", "GOARCH="+runtime.GOARCH)
	if output, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build the Linux agent: %v\n%s", err, output)
	}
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
	const image = "machinarchy-root-executor-test:local"
	docker(t, "build", "-q", "-t", image, "-f", filepath.Join(root, "deployments", "testing", "root-executor.Dockerfile"), contextDir)
	overSSH, overAgent := startRootExecutorHost(t, image), startRootExecutorHost(t, image)
	// A second SSH host, so a rollout has a canary and a second batch.
	overSSH2 := startRootExecutorHost(t, image)
	// A third host is prepared by the server itself (ADR-075 §4.4).
	prepared := startRootExecutorHost(t, image)
	preparedAddr := strings.Split(docker(t, "port", prepared.id, "22/tcp"), "\n")[0]
	_, preparedPort, err := net.SplitHostPort(preparedAddr)
	if err != nil {
		t.Fatal(err)
	}

	sshAddr := strings.Split(docker(t, "port", overSSH.id, "22/tcp"), "\n")[0]
	_, sshPort, err := net.SplitHostPort(sshAddr)
	if err != nil {
		t.Fatal(err)
	}
	ssh2Addr := strings.Split(docker(t, "port", overSSH2.id, "22/tcp"), "\n")[0]
	_, ssh2Port, err := net.SplitHostPort(ssh2Addr)
	if err != nil {
		t.Fatal(err)
	}
	password := randomText(t, 16)
	overSSH.sh(t, "useradd -m deploy && echo 'deploy:"+password+"' | chpasswd")
	overSSH2.sh(t, "useradd -m deploy && echo 'deploy:"+password+"' | chpasswd")
	fingerprints2 := strings.Fields(overSSH2.sh(t, "for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $key; done | cut -d' ' -f2"))
	// The client may negotiate any of the host's key types.
	fingerprints := strings.Fields(overSSH.sh(t, "for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $key; done | cut -d' ' -f2"))

	port, grpcPort := freePort(t), freePort(t)
	// Docker Desktop reaches the host's loopback; a Linux engine does not.
	grpcHost := "127.0.0.1"
	if runtime.GOOS == "linux" {
		grpcHost = "0.0.0.0"
	}
	// TLS, so the agent presents its client certificate (ADR-069).
	certificate, privateKey := selfSigned(t, "host.docker.internal")
	env := append([]string{
		"MACHINARCHY_AGENT_GATEWAY_GRPC_CERT_FILE=" + secretFile(t, work, "grpc.crt", certificate),
		"MACHINARCHY_AGENT_GATEWAY_GRPC_KEY_FILE=" + secretFile(t, work, "grpc.key", privateKey),
		"MACHINARCHY_ENVIRONMENT=development",
		fmt.Sprintf("MACHINARCHY_LISTEN_ADDR=127.0.0.1:%d", port),
		fmt.Sprintf("MACHINARCHY_AGENT_GATEWAY_GRPC_ADDR=%s:%d", grpcHost, grpcPort),
		"MACHINARCHY_AGENT_GATEWAY_ENABLED=true",
		"MACHINARCHY_OPERATOR_TOKEN=" + randomText(t, 24),
		"MACHINARCHY_ENCRYPTION_SECRET=" + randomText(t, 24),
		"MACHINARCHY_BOOTSTRAP_ADMIN_PASSWORD=e2e-owner-secret-phrase",
		"MACHINARCHY_EXECUTOR_DIR=" + executors,
		"MACHINARCHY_SSH_ALLOW_LOOPBACK=true",
		"MACHINARCHY_SSH_ALLOWED_PORTS=" + sshPort + "," + preparedPort + "," + ssh2Port,
		// The shortest interval, for the drift and enforce checks.
		"MACHINARCHY_DRIFT_CHECK_INTERVAL=1m",
	}, databaseEnv(t, work)...)
	// The same checks through NATS (ADR-082).
	if os.Getenv("MACHINARCHY_E2E_BROKER_ENGINE") == "nats" {
		ns := natstest.Start(t)
		env = append(env, "MACHINARCHY_BROKER_ENGINE=nats", "MACHINARCHY_BROKER_NATS_URL="+ns.URL,
			"MACHINARCHY_BROKER_NATS_CREDENTIALS_FILE="+ns.ControllerCredentials(t, natsbus.ControllerPermissions()))
	}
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

	var secret struct {
		ID             string `json:"id"`
		CurrentVersion uint64 `json:"currentVersion"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/secrets", map[string]any{"name": "ssh", "purpose": "ssh-credential", "value": password}, &secret); status != http.StatusCreated {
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
	var created struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/managed/hosts", map[string]any{"name": "over-ssh", "spec": map[string]any{
		"accessProfileId": profile.ID, "accessTarget": map[string]any{"endpoint": sshAddr, "trust": fingerprints}}}, &created); status != http.StatusCreated {
		t.Fatalf("create SSH host: %d", status)
	}
	sshID := created.Metadata.ID
	if status := client.do(t, http.MethodPost, "/api/v1/managed/hosts", map[string]any{"name": "over-ssh-2", "spec": map[string]any{
		"accessProfileId": profile.ID, "accessTarget": map[string]any{"endpoint": ssh2Addr, "trust": fingerprints2}}}, &created); status != http.StatusCreated {
		t.Fatalf("create second SSH host: %d", status)
	}
	ssh2ID := created.Metadata.ID
	agentProfileID := agentProfile(t, client)
	agentID := agentHost(t, client, agentProfileID, "over-agent")

	// expect runs a task on both hosts and requires the same outcome of each.
	expect := func(task, state, class string) {
		t.Helper()
		op := runCapability(t, client, task, sshID, agentID)
		for name, id := range map[string]string{"SSH": sshID, "agent": agentID} {
			gotState, output, gotClass := op.target(id)
			if gotState != state || gotClass != class {
				t.Fatalf("%s on the %s host: %s %s %q, want %s %s", task, name, gotState, gotClass, output, state, class)
			}
		}
	}

	testPrepare(t, client, prepared, preparedAddr)

	// The agent host: the agent and the root executor, then enrolment.
	enrol := func(h rootExecutorHost, id string, agentCount int) {
		t.Helper()
		h.install(t, id, key.PublicKey)
		hostname := h.sh(t, "hostname")
		h.sh(t, "printf '%s' '"+certificate+"' >/etc/machinarchy-agent/ca.crt; chmod 0644 /etc/machinarchy-agent/ca.crt")
		h.sh(t, fmt.Sprintf(`printf '%%s\n' MACHINARCHY_ENVIRONMENT=development MACHINARCHY_AGENT_SERVER_URL=https://host.docker.internal:%d \
			MACHINARCHY_AGENT_SERVER_CA_FILE=/etc/machinarchy-agent/ca.crt \
			MACHINARCHY_AGENT_CONTROLLER_PUBLIC_KEY=%s MACHINARCHY_AGENT_ENROLLMENT_TOKEN=%s >/etc/machinarchy-agent/agent.env
			systemctl enable --now machinarchy-agent`, grpcPort, key.PublicKey, hostToken(t, client, id, hostname)))
		waitFor(t, 30*time.Second, "agent enrolment", func() bool {
			var agents agentList
			if client.do(t, http.MethodGet, "/api/v1/agents", nil, &agents) != http.StatusOK || len(agents.Items) != agentCount {
				return false
			}
			return !slices.ContainsFunc(agents.Items, func(a agentListItem) bool { return !a.Connected })
		})
	}
	enrol(overAgent, agentID, 1)
	if got := overAgent.sh(t, "systemctl show machinarchy-agent -p NoNewPrivileges --value"); got != "yes" {
		t.Fatalf("the installed agent unit has NoNewPrivileges=%s", got)
	}

	// A host without the service, here the SSH host before installing.
	op := runCapability(t, client, "executor.probe", sshID)
	if state, _, class := op.target(sshID); state != "Failed" || class != "privileged_executor_missing" {
		t.Fatalf("no service: %s %s", state, class)
	}
	// Installed, but the login user is not in the group.
	overSSH.install(t, sshID, key.PublicKey)
	op = runCapability(t, client, "executor.probe", sshID)
	if state, _, class := op.target(sshID); state != "Failed" || class != "privileged_executor_denied" {
		t.Fatalf("outside the group: %s %s", state, class)
	}
	overSSH.sh(t, "usermod -aG machinarchy-exec deploy")

	// The empty allow list is the host's veto; nothing was written.
	expect("executor.probe", "Failed", "task_not_allowed_on_host")
	for _, h := range []rootExecutorHost{overSSH, overAgent} {
		h.sh(t, "test ! -e /var/lib/machinarchy-executor/probe")
		h.sh(t, "echo executor.probe >>/etc/machinarchy/executor/allow")
	}
	expect("executor.probe", "Succeeded", "")
	both := runCapability(t, client, "executor.probe", sshID, agentID)
	overSSH2.install(t, ssh2ID, key.PublicKey)
	overSSH2.sh(t, "usermod -aG machinarchy-exec deploy; echo executor.probe >>/etc/machinarchy/executor/allow")
	testConfigTasks(t, client, env, both.ID, sshID, agentID, overSSH, overAgent)
	for _, h := range []rootExecutorHost{overSSH, overAgent} {
		if got := h.sh(t, "stat -c '%U %a' /var/lib/machinarchy-executor/probe"); !strings.HasPrefix(got, "root ") {
			t.Fatalf("probe file: %s", got)
		}
	}

	// An unprivileged task never reaches the socket.
	instances := func(h rootExecutorHost) string {
		return h.sh(t, "systemctl show machinarchy-executor.socket -p NAccepted --value")
	}
	before := []string{instances(overSSH), instances(overAgent)}
	for _, count := range before {
		if count == "" || count == "0" {
			t.Fatalf("accepted connections are not counted: %q", before)
		}
	}
	// Both Hosts report the service and its version.
	for _, id := range []string{sshID, agentID} {
		waitFor(t, 30*time.Second, "the RootExecutor condition of "+id, func() bool {
			var host struct {
				Status struct {
					Conditions []struct{ Type, Status, Reason, Message string } `json:"conditions"`
				} `json:"status"`
			}
			if client.do(t, http.MethodGet, "/api/v1/managed/hosts/"+id, nil, &host) != http.StatusOK {
				return false
			}
			for _, c := range host.Status.Conditions {
				if c.Type == "RootExecutor" {
					return c.Status == "True" && c.Reason == "RootExecutorPresent" && strings.HasPrefix(c.Message, "root executor ")
				}
			}
			return false
		})
	}
	expect("system.facts", "Succeeded", "")
	if after := []string{instances(overSSH), instances(overAgent)}; after[0] != before[0] || after[1] != before[1] {
		t.Fatalf("system.facts reached the root executor: %v -> %v", before, after)
	}

	// The agent outside the group is refused like the SSH login before.
	overAgent.sh(t, "gpasswd -d machagent machinarchy-exec && systemctl restart machinarchy-agent")
	op = runCapability(t, client, "executor.probe", agentID)
	if state, _, class := op.target(agentID); state != "Failed" || class != "privileged_executor_denied" {
		t.Fatalf("agent outside the group: %s %s", state, class)
	}
	overAgent.sh(t, "usermod -aG machinarchy-exec machagent && systemctl restart machinarchy-agent")
	// The three long flows mostly wait on the server's timers, so they run side
	// by side, each on its own Hosts. All agents enrol first: enrolment waits
	// for every agent to be connected, and one flow cuts its agent off. The
	// flows start after the socket-count checks, because their drift checks go
	// through the root executor too.
	overAgent2, overAgent3 := startRootExecutorHost(t, image), startRootExecutorHost(t, image)
	agent2ID := agentHost(t, client, agentProfileID, "over-agent-2")
	enrol(overAgent2, agent2ID, 2)
	agent3ID := agentHost(t, client, agentProfileID, "over-agent-3")
	enrol(overAgent3, agent3ID, 3)
	t.Run("flows", func(t *testing.T) {
		flow := func(name string, run func(t *testing.T)) {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				run(t)
			})
		}
		flow("configuration over SSH", func(t *testing.T) {
			testConfigurationPath(t, client, "e2e-path", sshID, ssh2ID, overSSH, overSSH2)
		})
		flow("configuration over agents", func(t *testing.T) {
			testConfigurationPath(t, client, "e2e-agent-path", agent2ID, agent3ID, overAgent2, overAgent3)
		})
		flow("local convergence", func(t *testing.T) {
			testLocalConvergence(t, client, agentID, overAgent)
		})
	})
	if t.Failed() {
		return
	}

	// A signature the host does not trust, and a request for another host.
	other := "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	for _, h := range []rootExecutorHost{overSSH, overAgent} {
		h.sh(t, "rm /var/lib/machinarchy-executor/probe; cp -p /etc/machinarchy/executor/trusted-keys /root/trusted-keys; echo "+other+" >/etc/machinarchy/executor/trusted-keys")
	}
	expect("executor.probe", "Failed", "bad_signature")
	for _, h := range []rootExecutorHost{overSSH, overAgent} {
		h.sh(t, "cp -p /root/trusted-keys /etc/machinarchy/executor/trusted-keys; echo another-host >/etc/machinarchy/executor/host-id")
	}
	expect("executor.probe", "Failed", "wrong_target")
	for _, h := range []rootExecutorHost{overSSH, overAgent} {
		h.sh(t, "test ! -e /var/lib/machinarchy-executor/probe")
	}
}

// testPrepare installs, changes and removes the root executor of a host with
// executor.prepare: a sudo login changes the host, and the normal login, which
// has no sudo, then uses the service.
func testPrepare(t *testing.T, client *api, host rootExecutorHost, address string) {
	t.Helper()
	login, admin := randomText(t, 16), randomText(t, 16)
	host.sh(t, "useradd -m app && echo 'app:"+login+"' | chpasswd && useradd -m admin && echo 'admin:"+admin+"' | chpasswd")
	host.sh(t, "echo 'admin ALL=(ALL) NOPASSWD: ALL' >/etc/sudoers.d/admin && chmod 0440 /etc/sudoers.d/admin")
	fingerprints := strings.Fields(host.sh(t, "for key in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $key; done | cut -d' ' -f2"))
	profile := func(name, user, password string) string {
		var secret struct {
			ID             string `json:"id"`
			CurrentVersion uint64 `json:"currentVersion"`
		}
		if status := client.do(t, http.MethodPost, "/api/v1/secrets", map[string]any{"name": name, "purpose": "ssh-credential", "value": password}, &secret); status != http.StatusCreated {
			t.Fatalf("create secret: %d", status)
		}
		var created struct {
			ID string `json:"id"`
		}
		if status := client.do(t, http.MethodPost, "/api/v1/managed/access-profiles", map[string]any{"name": name, "spec": map[string]any{
			"connectorKind": "ssh", "username": user, "authenticationMethod": "password", "enabled": true,
			"credential": map[string]any{"id": secret.ID, "version": secret.CurrentVersion}}}, &created); status != http.StatusCreated {
			t.Fatalf("create Access Profile %s: %d", name, status)
		}
		return created.ID
	}
	own, sudo, noSudo := profile("app", "app", login), profile("admin", "admin", admin), profile("app-again", "app", login)
	var created struct {
		Metadata struct {
			ID string `json:"id"`
		} `json:"metadata"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/managed/hosts", map[string]any{"name": "prepared", "spec": map[string]any{
		"accessProfileId": own, "accessTarget": map[string]any{"endpoint": address, "trust": fingerprints}}}, &created); status != http.StatusCreated {
		t.Fatalf("create host: %d", status)
	}
	id := created.Metadata.ID

	// A fresh code (ADR-123) is needed to confirm alone and to make an owner. A
	// used one is refused, so each takes the next step, at most one ahead.
	var setup struct{ Key string }
	if status := client.do(t, http.MethodPost, "/api/v1/me/second-factor", map[string]any{"password": "e2e-owner-secret-phrase"}, &setup); status != http.StatusOK {
		t.Fatalf("set up second factor: %d", status)
	}
	factor, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(setup.Key, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	step := domain.TOTPStep(time.Now())
	if status := client.do(t, http.MethodPost, "/api/v1/me/second-factor/confirm", map[string]any{"code": domain.TOTPCode(factor, step)}, nil); status != http.StatusOK {
		t.Fatalf("confirm second factor: %d", status)
	}
	withCode := func() *api {
		step = max(step+1, domain.TOTPStep(time.Now()))
		for domain.TOTPStep(time.Now()) < step-1 {
			time.Sleep(time.Second)
		}
		return &api{base: client.base, token: client.token, code: domain.TOTPCode(factor, step)}
	}

	// The only owner confirms: from an assignment to a compliant host without
	// editing a file on it (ADR-133 §5).
	alone := func(path string) {
		t.Helper()
		if status := client.do(t, http.MethodPost, path, nil, nil); status != http.StatusForbidden {
			t.Fatalf("without a code: %d", status)
		}
		if status := withCode().do(t, http.MethodPost, path, nil, nil); status != http.StatusOK {
			t.Fatalf("confirmation: %d", status)
		}
	}
	decide := alone
	// change runs between the look and the approval.
	change := func() {}
	prepare := func(request map[string]any, state, class string) {
		t.Helper()
		look := runCapability(t, client, "executor.look", id)
		if gotState, output, gotClass := look.target(id); gotState != "Succeeded" {
			t.Fatalf("look: %s %s %q", gotState, gotClass, output)
		}
		request["lookId"] = look.ID
		var made struct {
			Operation operationView `json:"operation"`
		}
		if status := client.do(t, http.MethodPost, "/api/v1/managed/host-preparations", request, &made); status != http.StatusCreated || made.Operation.Status.State != "PendingApproval" {
			t.Fatalf("prepare %v: %d %+v", request, status, made)
		}
		change()
		decide("/api/v1/managed/operations/" + made.Operation.ID + "/approve")
		got := waitOperation(t, client, made.Operation.ID)
		if gotState, output, gotClass := got.target(id); gotState != state || gotClass != class {
			t.Fatalf("executor.prepare %v: %s %s %q, want %s %s", request, gotState, gotClass, output, state, class)
		}
	}
	probe := func(state, class string) {
		t.Helper()
		op := runCapability(t, client, "executor.probe", id)
		if gotState, _, gotClass := op.target(id); gotState != state || gotClass != class {
			t.Fatalf("probe: %s %s, want %s %s", gotState, gotClass, state, class)
		}
	}
	untouched := "test ! -e /etc/machinarchy && test ! -e /usr/local/libexec/machinarchy && ! getent group machinarchy-exec"

	var configuration struct{ ID string }
	if status := client.do(t, http.MethodPost, "/api/v1/managed/configurations", map[string]any{"name": "e2e-prepared", "document": "apiVersion: " + configv1.APIVersion + `
items:
  - {id: file, type: file, spec: {path: /etc/prepared.conf, content: prepared}}
`}, &configuration); status != http.StatusCreated {
		t.Fatalf("create configuration: %d", status)
	}
	compliant := func() (assignmentID string) {
		t.Helper()
		var assignment struct{ ID string }
		if status := client.do(t, http.MethodPost, "/api/v1/managed/config-assignments", map[string]any{"name": "e2e-prepared", "configurationId": configuration.ID,
			"revision": 1, "targets": map[string]any{"include": []string{id}}, "maxTargets": 1}, &assignment); status != http.StatusCreated {
			t.Fatalf("create assignment: %d", status)
		}
		prepare(map[string]any{"accessProfileId": sudo, "assignments": []string{"e2e-prepared"}}, "Succeeded", "")
		plan := planOf(t, client, assignment.ID)
		var applied service.ConfigApplyView
		if status := client.do(t, http.MethodPost, "/api/v1/managed/config-plans/"+string(plan.ID)+"/apply", map[string]any{"hash": plan.Hash}, &applied); status != http.StatusCreated {
			t.Fatalf("apply: %d", status)
		}
		waitFor(t, time.Minute, "the apply", func() bool {
			return client.do(t, http.MethodGet, "/api/v1/managed/config-plans/"+string(plan.ID)+"/apply", nil, &applied) == http.StatusOK && applied.State != service.ConfigApplyPending
		})
		if again := planOf(t, client, assignment.ID); len(again.Hosts) != 1 || len(again.Hosts[0].Items) != 1 || again.Hosts[0].Items[0].Status != configv1.StatusCompliant {
			t.Fatalf("after the apply: %+v", again)
		}
		host.sh(t, "grep -qx prepared /etc/prepared.conf")
		return assignment.ID
	}
	remove := func(assignmentID string) {
		t.Helper()
		if status := client.do(t, http.MethodDelete, "/api/v1/managed/config-assignments/"+assignmentID+"?resourceVersion=1", nil, nil); status >= 300 {
			t.Fatalf("delete assignment: %d", status)
		}
	}
	remove(compliant())
	prepare(map[string]any{"accessProfileId": sudo, "remove": true}, "Succeeded", "")
	host.sh(t, "test ! -e /etc/machinarchy && groupdel machinarchy-exec && rm /etc/prepared.conf")

	var link struct {
		ID    int    `json:"id"`
		Token string `json:"token"`
	}
	if status := client.do(t, http.MethodPost, "/api/v1/members", map[string]any{"username": "second", "role": "operator"}, &link); status != http.StatusCreated {
		t.Fatalf("add member: %d", status)
	}
	password := randomText(t, 24)
	anonymous := &api{base: client.base}
	if status := anonymous.do(t, http.MethodPost, "/api/auth/invitations/accept", map[string]any{"token": link.Token, "username": "second", "password": password}, nil); status >= 300 || status == 0 {
		t.Fatalf("accept invitation: %d", status)
	}
	if status := withCode().do(t, http.MethodPut, fmt.Sprintf("/api/v1/members/%d/role", link.ID), map[string]any{"role": "owner"}, nil); status != http.StatusOK {
		t.Fatalf("make owner: %d", status)
	}
	var session struct {
		Token string `json:"token"`
	}
	if status := anonymous.do(t, http.MethodPost, "/api/auth/login", map[string]string{"username": "second", "password": password}, &session); status != http.StatusOK {
		t.Fatalf("second login: %d", status)
	}
	second := &api{base: client.base, token: session.Token}
	decide = func(path string) {
		t.Helper()
		if status := client.do(t, http.MethodPost, path, nil, nil); status != http.StatusForbidden {
			t.Fatalf("self-approval: %d", status)
		}
		if status := second.do(t, http.MethodPost, path, nil, nil); status != http.StatusOK {
			t.Fatalf("approval: %d", status)
		}
	}

	// A login without sudo changes nothing.
	prepare(map[string]any{"accessProfileId": noSudo, "allow": []string{"executor.probe"}}, "Failed", "sudo_unavailable")
	host.sh(t, untouched)

	prepare(map[string]any{"accessProfileId": sudo, "allow": []string{"executor.probe"}}, "Succeeded", "")
	probe("Succeeded", "")
	host.sh(t, "test \"$(stat -c '%U %a' /usr/local/libexec/machinarchy/executor)\" = 'root 755'")
	host.sh(t, "id -nG app | grep -qw machinarchy-exec && ! id -nG app | grep -qw sudo && systemctl is-enabled machinarchy-executor.socket")

	// What somebody writes by hand stays, byte for byte.
	const allow = "/etc/machinarchy/executor/allow"
	host.sh(t, "printf '# mine\\n system.facts \\n\\n' >/tmp/mine; cat /tmp/mine "+allow+" >/tmp/both; cat /tmp/both >"+allow)
	mine := func() {
		t.Helper()
		host.sh(t, "head -c $(wc -c </tmp/mine) "+allow+" | cmp - /tmp/mine")
	}

	// The same with a second owner's approval.
	assigned := compliant()
	mine()
	remove(assigned)

	// A list that somebody changed after the look is not touched.
	change = func() { host.sh(t, "echo '# later' >>"+allow+"; sha256sum "+allow+" >/tmp/later") }
	prepare(map[string]any{"accessProfileId": sudo, "dropUnused": true}, "Failed", "allow_list_changed")
	host.sh(t, "sha256sum -c /tmp/later")
	change = func() {}

	// One that changes while the host is being prepared stays too, and the run does
	// not say that nothing was written. This systemctl edits it at the right moment.
	host.sh(t, "printf '#!/bin/sh\\n[ \"$1\" != daemon-reload ] || echo \"# late\" >>"+allow+"\\nexec /usr/bin/systemctl \"$@\"\\n' >/usr/sbin/systemctl; chmod 755 /usr/sbin/systemctl")
	prepare(map[string]any{"accessProfileId": sudo, "dropUnused": true}, "Failed", "allow_list_changed_late")
	host.sh(t, "rm /usr/sbin/systemctl; test \"$(tail -n 1 "+allow+")\" = '# late' && grep -q prepared.conf "+allow)
	mine()

	// Nothing needs the lines of the assignment now; then the probe goes too.
	prepare(map[string]any{"accessProfileId": sudo, "dropUnused": true}, "Succeeded", "")
	host.sh(t, "! grep -q prepared.conf "+allow)
	probe("Succeeded", "")
	prepare(map[string]any{"accessProfileId": sudo, "drop": []string{"executor.probe"}}, "Succeeded", "")
	mine()
	probe("Failed", "task_not_allowed_on_host")

	// The service goes; the file stays while it has lines by hand.
	prepare(map[string]any{"accessProfileId": sudo, "remove": true}, "Succeeded", "")
	mine()
	host.sh(t, "test ! -e /usr/local/libexec/machinarchy && ! grep -q 'machinarchy: begin' "+allow+" && rm "+allow)
	prepare(map[string]any{"accessProfileId": sudo, "remove": true}, "Succeeded", "")
	probe("Failed", "privileged_executor_missing")
	host.sh(t, "test ! -e /etc/machinarchy && test ! -e /usr/local/libexec/machinarchy && ! id -nG app | grep -qw machinarchy-exec")
}

// selfSigned returns a PEM certificate for name, usable as its own CA, and its
// key.
func selfSigned(t *testing.T, name string) (certificate, key string) {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, public, private)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}))
}
