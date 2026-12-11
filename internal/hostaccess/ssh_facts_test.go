package hostaccess_test

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/operationstest"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
	"github.com/machinarchy/machinarchy/internal/testutil/sshtest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// How the test Host answers the next exec.
const (
	replyShell   = iota // a real shell runs the command
	replyGarbage        // the executor starts but answers nothing usable
	replyHang           // no answer until the client goes away
)

// system.facts on SSH Hosts, with execution disabled (the default): the real
// connector, credential authorizer, store and worker.
func TestSSHSystemFacts(t *testing.T) {
	t.Parallel()
	var mode atomic.Int32
	executortest.Dir(t)
	shell := sshtest.ShellExec("", t.TempDir())
	server := sshtest.Start(t, sshtest.Options{Password: "facts-secret", ExecStreams: func(ctx context.Context, command string, stdout, stderr io.Writer) int {
		// The upload checks run normally; only the task's session misbehaves.
		task := strings.Contains(command, "state=not_installed")
		switch {
		case task && mode.Load() == replyGarbage:
			_, _ = io.Copy(io.Discard, stdout.(io.Reader)) // the request
			_, _ = io.WriteString(stdout, "@@MF1 os Linux\n")
			return 0
		case task && mode.Load() == replyHang:
			<-ctx.Done()
			return 1
		}
		return shell(ctx, command, stdout, stderr)
	}})

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "facts.db"))
	stores, err := store.Open(ctx, store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "facts.db"),
		EncryptionSecret: "integration-key-material-that-is-long-enough"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	key := []byte("0123456789abcdef0123456789abcdef")
	newSecrets := func(workload secrets.WorkloadID) *secrets.Service {
		authorizer, err := secrets.NewProfileAuthorizer(e2eBindings{stores}, workload)
		if err != nil {
			t.Fatal(err)
		}
		s, err := secrets.New(stores.Management, &secrets.LocalProvider{KeyID: "test-key", Key: key}, authorizer)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	apiSecrets := newSecrets(secrets.WorkloadControlManager)
	owner := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner}
	secret, err := apiSecrets.Create(ctx, owner, secrets.Input{Name: "facts", Purpose: secrets.PurposeSSHCredential, Value: "facts-secret"})
	if err != nil {
		t.Fatal(err)
	}
	disabled := func() domain.ExecutionPolicy { return domain.ExecutionPolicy{} }
	application, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles,
		Operations: stores.Operations, ExecutionPolicy: disabled, Secrets: apiSecrets})
	if err != nil {
		t.Fatal(err)
	}
	profile := func(name string, spec resource.AccessProfileSpec) *resource.AccessProfile {
		p, err := application.CreateAccessProfile(ctx, owner, name, "", spec)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	overSSH := profile("ssh", resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy",
		Authentication: resource.AuthenticationPassword, Enabled: true,
		Credential: resource.SecretReference{ID: secret.ID, Version: secret.CurrentVersion}})
	agents := profile("agent", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	host := func(name string, p *resource.AccessProfile, target resource.HostAccessTarget) *resource.Host {
		h, err := application.CreateHost(ctx, owner, name, nil, resource.HostSpec{AccessProfileID: p.ID, AccessTarget: target})
		if err != nil {
			t.Fatal(err)
		}
		return h
	}
	web := host("web", overSSH, resource.HostAccessTarget{Endpoint: server.Addr(), Trust: []string{server.Fingerprint}})
	changed := host("changed", overSSH, resource.HostAccessTarget{Endpoint: server.Addr(), Trust: []string{"SHA256:" + strings.Repeat("A", 43)}})
	edge := host("edge", agents, resource.HostAccessTarget{})

	connector, err := hostaccess.NewSSHConnector(newSecrets(secrets.WorkloadDispatcher),
		netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}, 4, 20*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	records := any(stores.ResourceHosts).(resource.HostExecutorRepository)
	client, err := executor.NewInstaller(executortest.Release(t), connector, records, executortest.Signer(t))
	if err != nil {
		t.Fatal(err)
	}
	// No agent gateway: SSH collection does not need one.
	startWorker := func() (stop func()) {
		stack, err := operationstest.Start(dispatch.Dependencies{Operations: stores.Operations,
			Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles, Connector: connector, Executor: client, ExecutionPolicy: disabled}, 2)
		if err != nil {
			t.Fatal(err)
		}
		stop = stack.Stop
		t.Cleanup(stop)
		return stop
	}
	submit := func(input string, h *resource.Host) resource.ID {
		t.Helper()
		spec := service.TaskRequest{Task: resource.TaskSpec{Name: "system.facts"}}
		if input != "" {
			spec.Task.Input = []byte(input)
		}
		op, err := application.SubmitOperation(ctx, owner, []resource.ID{h.Metadata.ID}, spec)
		if err != nil {
			t.Fatal(err)
		}
		return op.ID
	}
	finished := func(id resource.ID) resource.OperationTarget {
		t.Helper()
		var op *resource.Operation
		waitFor(t, func() bool {
			current, err := stores.Operations.GetOperation(ctx, 1, id)
			op = current
			return err == nil && current.IsTerminal()
		})
		return op.Status.Targets[0]
	}
	facts := stores.Operations.(resource.HostFactsRepository)
	refused := func(id resource.ID, h *resource.Host, class resource.ErrorClass) {
		t.Helper()
		got := finished(id)
		if got.State != resource.TargetFailed || got.Result == nil || got.Result.ErrorClass != class || got.Result.Output != "" {
			t.Fatalf("target = %s %+v, want failed %s", got.State, got.Result, class)
		}
		if _, err := facts.GetHostFacts(ctx, 1, h.Metadata.ID); !errors.Is(err, resource.ErrHostFactsNotFound) {
			t.Fatalf("facts stored for a failed collection: %v", err)
		}
	}

	if _, err := application.SubmitOperation(ctx, owner, []resource.ID{web.Metadata.ID},
		service.TaskRequest{Task: resource.TaskSpec{Name: "service.status", Input: []byte(`{"service":"ssh.service"}`)}}); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("another capability on an SSH Host: %v", err)
	}

	stop := startWorker()
	refused(submit("", changed), changed, "host_key_rejected")
	if server.Execs() != 0 || server.AuthAttempts() != 0 {
		t.Fatalf("a Host with another key got %d logins and %d commands", server.AuthAttempts(), server.Execs())
	}
	refused(submit(`{"command":"id"}`, web), web, "invalid_input")
	if server.Execs() != 0 {
		t.Fatal("a command was sent for a refused input")
	}
	mode.Store(replyGarbage)
	refused(submit("", web), web, "executor_no_reply")

	// Cancelling ends a collection that hangs.
	mode.Store(replyHang)
	// The build is already there: the second session is the task itself.
	execs := server.Execs()
	id := submit("", web)
	waitFor(t, func() bool { return server.Execs() > execs+1 })
	if _, err := application.CancelOperation(ctx, owner, id); err != nil {
		t.Fatal(err)
	}
	waitForOperation(ctx, t, stores, 1, id, resource.OperationCancelled)

	// A worker that stops mid-collection ends the target: it was dispatched,
	// so it is never collected again (ADR-074 §3). A new submit collects.
	execs = server.Execs()
	id = submit("", web)
	waitFor(t, func() bool { return server.Execs() > execs+1 })
	stop()
	interrupted, err := stores.Operations.GetOperation(ctx, 1, id)
	if err != nil || !interrupted.IsTerminal() || interrupted.Status.Targets[0].State != resource.TargetInterrupted ||
		interrupted.Status.Targets[0].Result == nil || interrupted.Status.Targets[0].Result.ErrorClass != resource.ErrorClassWorkerStopped {
		t.Fatalf("after the worker stopped: %+v, %v", interrupted, err)
	}
	execs = server.Execs()
	mode.Store(replyShell)
	startWorker()
	time.Sleep(2 * time.Second)
	if server.Execs() != execs {
		t.Fatal("an interrupted collection was run again")
	}
	got := finished(submit("", web))
	if got.State != resource.TargetSucceeded || got.Result == nil || !strings.Contains(got.Result.Output, `"architecture":"`+runtime.GOARCH+`"`) {
		t.Fatalf("target = %s %+v", got.State, got.Result)
	}
	stored, err := facts.GetHostFacts(ctx, 1, web.Metadata.ID)
	if err != nil || stored.OSPlatform != runtime.GOOS || stored.Architecture != runtime.GOARCH || stored.LogicalCPUs < 1 || stored.Kernel == "" {
		t.Fatalf("stored facts = %+v, %v", stored, err)
	}

	// Preview selects SSH and agent Hosts by the same facts.
	if err := facts.SaveHostFacts(ctx, resource.HostFacts{WorkspaceID: 1, HostID: edge.Metadata.ID, CollectedAt: time.Now(),
		OSPlatform: runtime.GOOS, Architecture: runtime.GOARCH, LogicalCPUs: 2}); err != nil {
		t.Fatal(err)
	}
	set, err := application.PreviewTargets(ctx, owner, domain.TargetRule{Selector: "facts.os=" + runtime.GOOS + ",facts.arch=" + runtime.GOARCH})
	if err != nil {
		t.Fatal(err)
	}
	matched := map[string]bool{}
	for _, h := range set.Matched {
		matched[h.Metadata.Name] = true
	}
	if len(matched) != 2 || !matched["web"] || !matched["edge"] {
		t.Fatalf("matched = %v, want web and edge", matched)
	}
}
