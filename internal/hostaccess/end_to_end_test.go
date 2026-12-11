package hostaccess_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/dispatch/probe"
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

type e2eBindings struct{ stores *store.Stores }

func (b e2eBindings) GetAccessProfile(c context.Context, w domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	return b.stores.ResourceProfiles.GetAccessProfile(c, w, id)
}
func (b e2eBindings) GetAccessProfileRevision(c context.Context, w domain.WorkspaceID, id resource.ID, n uint64) (*resource.AccessProfileRevision, error) {
	return b.stores.ResourceProfiles.GetAccessProfileRevision(c, w, id, n)
}
func (b e2eBindings) GetHost(c context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	return b.stores.ResourceHosts.GetHost(c, w, id)
}
func (b e2eBindings) GetOperation(c context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	return b.stores.Operations.GetOperation(c, w, id)
}

func TestManagedHostAndOperationEndToEnd(t *testing.T) {
	executortest.Dir(t) // before the server: it sets up PATH for its commands
	home := t.TempDir()
	server := sshtest.Start(t, sshtest.Options{Password: "e2e-secret", ExecStreams: sshtest.ShellExec("", home)})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dbPath := filepath.Join(t.TempDir(), "phase-h.db")
	if err := os.Chmod(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, dbPath)
	stores, err := store.Open(ctx, store.Config{Engine: store.EngineSQLite, SQLitePath: dbPath, EncryptionSecret: "integration-key-material-that-is-long-enough"})
	if err != nil {
		t.Fatal(err)
	}
	defer stores.Close()
	const workspace = 1
	key := []byte("0123456789abcdef0123456789abcdef")
	cmAuth, err := secrets.NewProfileAuthorizer(e2eBindings{stores}, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	opAuth, err := secrets.NewProfileAuthorizer(e2eBindings{stores}, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	cmSecrets, err := secrets.New(stores.Management, &secrets.LocalProvider{KeyID: "test-key", Key: key}, cmAuth)
	if err != nil {
		t.Fatal(err)
	}
	opSecrets, err := secrets.New(stores.Management, &secrets.LocalProvider{KeyID: "test-key", Key: key}, opAuth)
	if err != nil {
		t.Fatal(err)
	}
	owner := domain.Principal{UserID: 1, WorkspaceID: workspace, Role: domain.RoleOwner}
	secret, err := cmSecrets.Create(ctx, owner, secrets.Input{Name: "managed-host", Purpose: secrets.PurposeSSHCredential, Value: "e2e-secret"})
	if err != nil {
		t.Fatal(err)
	}
	policy := domain.ExecutionPolicy{Enabled: true, AllowAny: true}
	application, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles,
		Operations: stores.Operations, ExecutionPolicy: func() domain.ExecutionPolicy { return policy }, Secrets: cmSecrets})
	if err != nil {
		t.Fatal(err)
	}
	profile, err := application.CreateAccessProfile(ctx, owner, "e2e-profile", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: secret.ID, Version: secret.CurrentVersion}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	host, err := application.CreateHost(ctx, owner, "e2e-host", nil, resource.HostSpec{AccessProfileID: profile.ID,
		AccessTarget: resource.HostAccessTarget{Endpoint: server.Addr(), Trust: []string{server.Fingerprint}}})
	if err != nil {
		t.Fatal(err)
	}
	connector, err := hostaccess.NewSSHConnector(cmSecrets, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}, 2, 5*time.Second, secrets.WorkloadControlManager)
	if err != nil {
		t.Fatal(err)
	}
	converger, err := hostaccess.NewHostReconciler(stores.ResourceProfiles, connector)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := controlmanager.NewEngine(controlmanager.Dependencies{Profiles: stores.ResourceProfiles, Outbox: stores.Outbox}, controlmanager.DefaultConfig())
	if err != nil {
		t.Fatal(err)
	}
	prober, err := probe.New(probe.Dependencies{Hosts: stores.ResourceHosts, Checker: converger})
	if err != nil {
		t.Fatal(err)
	}
	hostController, err := controlmanager.NewHostController(stores.ResourceHosts, prober)
	if err != nil {
		t.Fatal(err)
	}
	hostController.SetWake(engine.Wake)
	prober.SetSink(hostController)
	probeCtx, stopProbes := context.WithCancel(ctx)
	probesDone := make(chan error, 1)
	go func() { probesDone <- prober.Start(probeCtx) }()
	t.Cleanup(func() {
		stopProbes()
		<-probesDone
	})
	if err = engine.Register(hostController); err != nil {
		t.Fatal(err)
	}
	engineCtx, stopEngine := context.WithCancel(ctx)
	engineDone := make(chan error, 1)
	go func() { engineDone <- engine.Start(engineCtx) }()
	waitFor(t, func() bool {
		current, e := stores.ResourceHosts.GetHost(ctx, workspace, host.Metadata.ID)
		return e == nil && condition(current, "Ready") == resource.ConditionTrue
	})

	op, err := application.SubmitOperation(ctx, owner, []resource.ID{host.Metadata.ID}, service.TaskRequest{Task: resource.ExecTask([]string{"printf", "phase-h"}, false, 20), Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	opConnector, err := hostaccess.NewSSHConnector(opSecrets, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(server.Port)}}, 2, 10*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		t.Fatal(err)
	}
	records := any(stores.ResourceHosts).(resource.HostExecutorRepository)
	client, err := executor.NewInstaller(executortest.Release(t), opConnector, records, executortest.Signer(t))
	if err != nil {
		t.Fatal(err)
	}
	opDeps := dispatch.Dependencies{Operations: stores.Operations, Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles,
		Executor: client, Connector: opConnector, ExecutionPolicy: func() domain.ExecutionPolicy { return policy }}
	stack, err := operationstest.Start(opDeps, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stack.Stop)
	waitFor(t, func() bool {
		current, e := stores.Operations.GetOperation(ctx, workspace, op.ID)
		return e == nil && current.IsTerminal()
	})
	completed, err := stores.Operations.GetOperation(ctx, workspace, op.ID)
	if err != nil {
		t.Fatal(err)
	}
	if completed.Status.State != resource.OperationSucceeded || completed.Status.Targets[0].Result == nil || !strings.Contains(completed.Status.Targets[0].Result.Stdout, "phase-h") {
		t.Fatalf("Operation result was not persisted: %+v", completed.Status)
	}
	slow, err := application.SubmitOperation(ctx, owner, []resource.ID{host.Metadata.ID}, service.TaskRequest{Task: resource.ExecTask([]string{"sleep", "1"}, false, 20), Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		current, e := stores.Operations.GetOperation(ctx, workspace, slow.ID)
		return e == nil && current.Status.State == resource.OperationSucceeded
	})
	cancelled, err := application.SubmitOperation(ctx, owner, []resource.ID{host.Metadata.ID}, service.TaskRequest{Task: resource.ExecTask([]string{"sh", "-c", "touch held; sleep 20"}, false, 20), Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		current, e := stores.Operations.GetOperation(ctx, workspace, cancelled.ID)
		// The target is marked Running before the SSH session opens; wait for
		// the command to reach the host, or the cancel can win the race and
		// the exec never happens.
		return e == nil && current.Status.State == resource.OperationRunning && len(current.Status.Targets) == 1 &&
			current.Status.Targets[0].State == resource.TargetRunning && exists(filepath.Join(home, "held"))
	})
	if _, err = application.CancelOperation(ctx, owner, cancelled.ID); err != nil {
		t.Fatal(err)
	}
	waitForOperation(ctx, t, stores, workspace, cancelled.ID, resource.OperationCancelled)
	stack.Stop()

	// Simulate a process crash after the remote execution began. Startup must
	// mark the result uncertain instead of replaying a potentially non-idempotent command.
	interrupted, err := application.SubmitOperation(ctx, owner, []resource.ID{host.Metadata.ID}, service.TaskRequest{Task: resource.ExecTask([]string{"should-not-replay"}, false, 20), Concurrency: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err = interrupted.Start(time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = stores.Operations.UpdateOperation(ctx, interrupted, interrupted.Revision-1); err != nil {
		t.Fatal(err)
	}
	// The dispatch was committed and its lease then expired with no result.
	progress, ok := stores.Operations.(resource.DispatchRepository)
	if !ok {
		t.Fatal("operation store does not support dispatch")
	}
	if err = progress.StartTargetDispatch(ctx, resource.StartTargetDispatchCommand{
		WorkspaceID: workspace,
		OperationID: interrupted.ID,
		HostID:      host.Metadata.ID,
		Owner:       "crashed",
		LeaseUntil:  time.Now().Add(-time.Second),
	}); err != nil {
		t.Fatal(err)
	}
	execs := server.Execs()
	recovered, err := operationstest.Start(opDeps, 1)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(recovered.Stop)
	waitFor(t, func() bool {
		current, e := stores.Operations.GetOperation(ctx, workspace, interrupted.ID)
		return e == nil && current.Status.State == resource.OperationInterrupted
	})
	recovered.Stop()
	if server.Execs() != execs {
		t.Fatalf("a lost dispatch was run again: %d commands, want %d", server.Execs(), execs)
	}
	latestHost, err := stores.ResourceHosts.GetHost(ctx, workspace, host.Metadata.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = stores.ResourceHosts.UpdateHostSpec(ctx, resource.UpdateHostSpecCommand{
		WorkspaceID:        workspace,
		ID:                 host.Metadata.ID,
		ExpectedRevision:   latestHost.Metadata.Revision,
		ExpectedGeneration: latestHost.Metadata.Generation,
		Spec: resource.HostSpec{Presence: resource.PresenceAbsent,
			AccessProfileID: profile.ID, AccessTarget: host.Spec.AccessTarget},
		Now: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		_, e := stores.ResourceHosts.GetHost(ctx, workspace, host.Metadata.ID)
		return errors.Is(e, resource.ErrHostNotFound)
	})
	stopEngine()
	if err = <-engineDone; err != nil {
		t.Fatal(err)
	}
	if server.Execs() != execs {
		t.Fatalf("remote exec count=%d, want %d: a lost run was sent again", server.Execs(), execs)
	}
}

func condition(host *resource.Host, name string) resource.ConditionStatus {
	for _, item := range host.Status.Conditions {
		if item.Type == name {
			return item.Status
		}
	}
	return resource.ConditionUnknown
}

// waitLimit is generous: a task uploads the executor first, and the full suite
// runs packages in parallel under the race detector.
const waitLimit = time.Minute

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition was not reached before timeout")
}

func waitForOperation(ctx context.Context, t *testing.T, stores *store.Stores, workspace domain.WorkspaceID, id resource.ID, expected resource.OperationState) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for time.Now().Before(deadline) {
		current, err := stores.Operations.GetOperation(ctx, workspace, id)
		if err == nil && current.Status.State == expected {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	current, err := stores.Operations.GetOperation(ctx, workspace, id)
	if err != nil {
		t.Fatalf("load Operation after waiting for %s: %v", expected, err)
	}
	t.Fatalf("Operation state = %s, want %s; status=%+v", current.Status.State, expected, current.Status)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}
