//go:build systemd

package systemd

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

const container = "machinarchy-systemd-test"

type host struct {
	t            *testing.T
	port         int
	key          string
	fingerprints []string
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func inside(t *testing.T, command string) string {
	t.Helper()
	out, _ := exec.Command("docker", "exec", container, "sh", "-c", command).CombinedOutput()
	return strings.TrimSpace(string(out))
}

func startHost(t *testing.T) *host {
	t.Helper()
	image := os.Getenv("MACHINARCHY_SYSTEMD_IMAGE")
	if image == "" {
		image = "machinarchy-systemd-test:local"
	}
	_ = exec.Command("docker", "rm", "-f", container).Run()
	docker(t, "run", "-d", "--name", container, "--privileged", "--cgroupns=host", "-v", "/sys/fs/cgroup:/sys/fs/cgroup:rw",
		"--tmpfs", "/run", "--tmpfs", "/run/lock", "-p", "127.0.0.1::22", image)
	t.Cleanup(func() { _ = exec.Command("docker", "rm", "-f", container).Run() })
	deadline := time.Now().Add(60 * time.Second)
	for {
		state := inside(t, "systemctl is-system-running")
		if state == "running" || state == "degraded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("systemd did not start: %s", state)
		}
		time.Sleep(500 * time.Millisecond)
	}
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(private, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	authorized := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
	for _, user := range []string{"root", "deploy", "nolinger"} {
		home := "/home/" + user
		if user == "root" {
			home = "/root"
		}
		inside(t, fmt.Sprintf("mkdir -p %[1]s/.ssh && echo '%[2]s' > %[1]s/.ssh/authorized_keys && chmod 700 %[1]s/.ssh && chmod 600 %[1]s/.ssh/authorized_keys && chown -R %[3]s %[1]s/.ssh", home, authorized, user))
	}
	_, portText, _ := net.SplitHostPort(docker(t, "port", container, "22/tcp"))
	port, _ := strconv.Atoi(portText)
	var fingerprints []string
	for _, line := range strings.Split(inside(t, "for k in /etc/ssh/ssh_host_*_key.pub; do ssh-keygen -lf $k; done"), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 {
			fingerprints = append(fingerprints, fields[1])
		}
	}
	for inside(t, "systemctl is-active ssh") != "active" {
		if time.Now().After(deadline) {
			t.Fatal("sshd did not start")
		}
		time.Sleep(200 * time.Millisecond)
	}
	return &host{t: t, port: port, key: string(pem.EncodeToMemory(block)), fingerprints: fingerprints}
}

// key resolves every credential to the test's private key.
type key string

func (k key) Resolve(context.Context, secrets.ResolutionRequest) ([]byte, error) {
	return []byte(k), nil
}

type records struct{}

func (records) SaveHostExecutor(_ context.Context, r resource.HostExecutor) (bool, error) {
	return false, r.Validate()
}

func (records) GetHostExecutor(context.Context, domain.WorkspaceID, resource.ID) (*resource.HostExecutor, error) {
	return nil, resource.ErrHostNotFound
}

// capture keeps what the client last sent.
type capture struct {
	executor.Runner
	command string
	input   []byte
}

func (c *capture) RunExecutor(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string, stdin io.Reader) (string, error) {
	if stdin != nil && strings.Contains(command, "state=not_installed") {
		c.command = command
		c.input, _ = io.ReadAll(stdin)
		stdin = bytes.NewReader(c.input)
	}
	return c.Runner.RunExecutor(ctx, host, profile, operationID, command, stdin)
}

// session is one login user's view of the container: the real connector and
// executor client.
type session struct {
	t         *testing.T
	client    *executor.Installer
	connector *hostaccess.SSHConnector
	runner    *capture
	host      *resource.Host
	profile   *resource.AccessProfileRevision
	signer    ed25519.PrivateKey
}

func (h *host) as(user string) *session {
	t := h.t
	t.Helper()
	connector, err := hostaccess.NewSSHConnector(key(h.key), netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(h.port)}},
		4, 60*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	release, err := executor.Load(os.Getenv("MACHINARCHY_EXECUTOR_DIR"))
	if err != nil {
		t.Fatalf("the pinned executor builds (MACHINARCHY_EXECUTOR_DIR): %v", err)
	}
	_, signer, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	runner := &capture{Runner: connector}
	client, err := executor.NewInstaller(release, runner, records{}, signer)
	if err != nil {
		t.Fatal(err)
	}
	profileID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	managed, err := resource.NewHost(1, 0, "managed", nil, resource.HostSpec{AccessProfileID: profileID, AccessTarget: resource.HostAccessTarget{
		Endpoint: net.JoinHostPort("127.0.0.1", strconv.Itoa(h.port)), Trust: h.fingerprints}}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	profile := &resource.AccessProfileRevision{ProfileID: profileID, WorkspaceID: 1, Revision: 1,
		Spec: resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: user, Authentication: resource.AuthenticationPrivateKey,
			Credential: resource.SecretReference{ID: "secret-id", Version: 1}, Enabled: true}}
	s := &session{t: t, client: client, connector: connector, runner: runner, host: managed, profile: profile, signer: signer}
	if _, err := client.Ensure(context.Background(), managed, profile, "op-1"); err != nil {
		t.Fatalf("install the executor as %s: %v", user, err)
	}
	return s
}

func (s *session) exec(target string, action agentv1.ExecAction, launch *agentv1.ExecLaunch) agentv1.ExecReply {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	reply, err := s.client.Exec(ctx, s.host, s.profile, "op-1", agentv1.ExecRequest{OperationID: "op-1", TargetID: target, Attempt: 1,
		Action: action, Launch: launch})
	if err != nil {
		s.t.Fatalf("%s %s: %v", action, target, err)
	}
	if reply.Refusal != nil {
		s.t.Fatalf("%s %s: refused %+v", action, target, reply.Refusal)
	}
	return reply
}

func run(detach bool, timeout int, argv ...string) *agentv1.ExecLaunch {
	input, err := json.Marshal(agentv1.ExecRunInput{Argv: argv})
	if err != nil {
		panic(err)
	}
	return &agentv1.ExecLaunch{Task: agentv1.TaskExecRun, Input: input, TimeoutSeconds: timeout, Detach: detach}
}

func (s *session) wait(target string, want agentv1.ExecState) agentv1.ExecReply {
	s.t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for {
		reply := s.exec(target, agentv1.ExecActionStatus, nil)
		if reply.State == want {
			return reply
		}
		if time.Now().After(deadline) {
			s.t.Fatalf("%s: state %+v, want %s", target, reply, want)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func output(stream *agentv1.ExecStream) string {
	if stream == nil {
		return ""
	}
	return string(stream.Data)
}

// refused sends input with command as a session of its own and returns the
// refusal code.
func (s *session) refused(command string, input []byte) string {
	s.t.Helper()
	out, err := s.connector.RunExecutor(context.Background(), s.host, s.profile, "op-1", command, bytes.NewReader(input))
	if err != nil {
		s.t.Fatal(err)
	}
	reply, err := agentv1.ParseExecReply([]byte(out))
	if err != nil || reply.Refusal == nil {
		s.t.Fatalf("not refused: %q, %v", out, err)
	}
	return reply.Refusal.Code
}

// processes counts processes whose whole command line is exactly cmdline
// (so neither the command's own `sh -c` nor this probe's shell match).
func processes(t *testing.T, cmdline string) int {
	t.Helper()
	out := inside(t, "pgrep -fx '"+cmdline+"' | wc -l")
	n, _ := strconv.Atoi(out)
	return n
}

func waitProcesses(t *testing.T, want int, cmdlines ...string) {
	t.Helper()
	count := func() int {
		n := 0
		for _, cmdline := range cmdlines {
			n += processes(t, cmdline)
		}
		return n
	}
	deadline := time.Now().Add(30 * time.Second)
	for count() != want {
		if time.Now().After(deadline) {
			t.Fatalf("%d processes run %q, want %d", count(), cmdlines, want)
		}
		time.Sleep(300 * time.Millisecond)
	}
}

func TestExecutorOnRealSystemd(t *testing.T) {
	h := startHost(t)
	root, deploy, nolinger := h.as("root"), h.as("deploy"), h.as("nolinger")

	t.Run("attached run and facts", func(t *testing.T) {
		reply := nolinger.exec("a-1", agentv1.ExecActionLaunch, run(false, 60, "sh", "-c", "echo out; echo err >&2; exit 3"))
		if reply.State != agentv1.ExecStateExited || *reply.ExitCode != 3 || output(reply.Stdout) != "out\n" || output(reply.Stderr) != "err\n" {
			t.Fatalf("reply = %+v", reply)
		}
		if reply = nolinger.exec("a-2", agentv1.ExecActionLaunch, run(false, 60, "printf", "%s", "$(id) 'quoted'")); output(reply.Stdout) != "$(id) 'quoted'" {
			t.Fatalf("argv was not passed as is: %q", output(reply.Stdout))
		}
		reply = nolinger.exec("a-3", agentv1.ExecActionLaunch, &agentv1.ExecLaunch{Task: agentv1.CapabilitySystemFacts, Input: []byte(`{}`), TimeoutSeconds: 60})
		var facts agentv1.SystemFacts
		if err := json.Unmarshal(reply.Output, &facts); err != nil || facts.OS.Platform != "linux" || facts.LogicalCPUs < 1 {
			t.Fatalf("facts = %s, %v", reply.Output, err)
		}
	})

	t.Run("refusals", func(t *testing.T) {
		deploy.exec("r-1", agentv1.ExecActionLaunch, run(false, 60, "true"))
		command, input := deploy.runner.command, append([]byte(nil), deploy.runner.input...)
		if code := deploy.refused(command, input); code != agentv1.RefusalReplayed {
			t.Fatalf("replay refused as %s", code)
		}
		if code := deploy.refused(strings.Replace(command, string(deploy.host.Metadata.ID), "another-host", 1), input); code != agentv1.RefusalWrongTarget {
			t.Fatalf("wrong target refused as %s", code)
		}
		_, other, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		_, envelope, err := agentv1.SplitExecInput(input)
		if err != nil {
			t.Fatal(err)
		}
		forged := append([]byte(agentv1.EncodePublicKey(other.Public().(ed25519.PublicKey))+"\n"), envelope...)
		if code := deploy.refused(command, forged); code != agentv1.RefusalBadSignature {
			t.Fatalf("wrong key refused as %s", code)
		}
		past := time.Now().Add(-time.Hour)
		expired, err := agentv1.SealExec(deploy.signer, &agentv1.ExecRequest{ProtocolVersion: agentv1.ProtocolVersion, CommandID: "expired-1",
			HostID: string(deploy.host.Metadata.ID), OperationID: "op-1", TargetID: "r-2", Attempt: 1, Action: agentv1.ExecActionLaunch,
			IssuedAt: past, ExpiresAt: past.Add(time.Minute), Launch: run(false, 60, "true")})
		if err != nil {
			t.Fatal(err)
		}
		if code := deploy.refused(command, expired); code != agentv1.RefusalExpired {
			t.Fatalf("expired request refused as %s", code)
		}
	})

	for _, c := range []struct {
		name, supervisor string
		s                *session
	}{
		{"root uses the system manager", agentv1.ExecSupervisorSystemd, root},
		{"a lingering user uses its user manager", agentv1.ExecSupervisorSystemdUser, deploy},
		{"a user without lingering falls back to setsid", agentv1.ExecSupervisorSetsid, nolinger},
	} {
		t.Run(c.name, func(t *testing.T) {
			c.s.t = t
			target := "t-" + c.s.profile.Spec.Username
			launched := c.s.exec(target, agentv1.ExecActionLaunch, run(true, 60, "echo", "from-"+target))
			if launched.Supervisor != c.supervisor {
				t.Fatalf("launch = %+v", launched)
			}
			status := c.s.wait(target, agentv1.ExecStateExited)
			if *status.ExitCode != 0 || output(status.Stdout) != "from-"+target+"\n" {
				t.Fatalf("status = %+v, stdout %q", status, output(status.Stdout))
			}
			if reply := c.s.exec(target, agentv1.ExecActionCleanup, nil); reply.Ack != agentv1.ExecAckDone {
				t.Fatalf("cleanup = %+v", reply)
			}
			c.s.wait(target, agentv1.ExecStateMissing)
		})
	}
	root.t, deploy.t, nolinger.t = t, t, t

	// The reason to prefer systemd: a process that escapes the command's
	// process group (setsid) is still in the unit's cgroup and is killed.
	t.Run("cancel kills escaped processes under systemd", func(t *testing.T) {
		root.t = t
		root.exec("t-4", agentv1.ExecActionLaunch, run(true, 600, "sh", "-c", "setsid sleep 9001 & sleep 9002"))
		root.wait("t-4", agentv1.ExecStateRunning)
		waitProcesses(t, 2, "sleep 9001", "sleep 9002")
		root.exec("t-4", agentv1.ExecActionCancel, nil)
		if status := root.wait("t-4", agentv1.ExecStateExited); !status.Cancelled {
			t.Fatalf("status = %+v", status)
		}
		waitProcesses(t, 0, "sleep 9001", "sleep 9002")
	})

	t.Run("host-side timeout", func(t *testing.T) {
		nolinger.t = t
		nolinger.exec("t-6", agentv1.ExecActionLaunch, run(true, 2, "sleep", "9005"))
		if status := nolinger.wait("t-6", agentv1.ExecStateExited); !status.TimedOut {
			t.Fatalf("status = %+v", status)
		}
		waitProcesses(t, 0, "sleep 9005")
	})

	// What a reboot does: the outcome is unknown, never a retry.
	t.Run("a killed run is lost", func(t *testing.T) {
		root.t = t
		root.exec("t-7", agentv1.ExecActionLaunch, run(true, 600, "sleep", "9006"))
		root.wait("t-7", agentv1.ExecStateRunning)
		inside(t, "systemctl list-units --no-legend 'machinarchy-*' | awk '{print $1}' | xargs -r systemctl stop")
		if status := root.wait("t-7", agentv1.ExecStateLost); status.ExitCode != nil {
			t.Fatalf("status = %+v", status)
		}
	})
}
