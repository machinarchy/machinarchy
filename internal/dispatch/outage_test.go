package dispatch_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/pkg/netpolicy"
)

// outage makes the first calls of one database query fail, as while
// PostgreSQL restarts.
type outage struct {
	mu    sync.Mutex
	query string
	left  int
}

// errDatabaseAway is what an executor client returns when the database kept it
// from sending a request.
var errDatabaseAway = fmt.Errorf("%w: %w", resource.ErrHostAccessUnavailable, resource.ErrNoAnswer)

func (o *outage) refuse(query string) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if query != o.query || o.left == 0 {
		return nil
	}
	o.left--
	return errors.New("dial tcp 127.0.0.1:5432: connect: connection refused")
}

func (o *outage) over() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.left == 0
}

type outageHosts struct {
	resource.HostRepository
	*outage
}

func (h outageHosts) GetHost(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.Host, error) {
	if err := h.refuse("host"); err != nil {
		return nil, err
	}
	return h.HostRepository.GetHost(ctx, w, id)
}

type outageProfiles struct {
	bindings
	*outage
}

func (p outageProfiles) GetAccessProfile(ctx context.Context, w domain.WorkspaceID, id resource.ID) (*resource.AccessProfile, error) {
	if err := p.refuse("access entry"); err != nil {
		return nil, err
	}
	return p.bindings.GetAccessProfile(ctx, w, id)
}

func (p outageProfiles) GetAccessProfileRevision(ctx context.Context, w domain.WorkspaceID, id resource.ID, n uint64) (*resource.AccessProfileRevision, error) {
	if err := p.refuse("access entry revision"); err != nil {
		return nil, err
	}
	return p.bindings.GetAccessProfileRevision(ctx, w, id, n)
}

// outageBindings is what the credential lookup reads.
type outageBindings struct {
	bindings
	*outage
}

func (b outageBindings) GetOperationTarget(ctx context.Context, w domain.WorkspaceID, op, host resource.ID) (resource.OperationState, resource.OperationTargetSpec, error) {
	if err := b.refuse("credential permission"); err != nil {
		return "", resource.OperationTargetSpec{}, err
	}
	return b.bindings.GetOperationTarget(ctx, w, op, host)
}

type outageSecrets struct {
	secrets.Repository
	*outage
}

func (s outageSecrets) GetSecretVersion(ctx context.Context, ref secrets.Ref) (secrets.StoredVersion, error) {
	if err := s.refuse("credential"); err != nil {
		return secrets.StoredVersion{}, err
	}
	return s.Repository.GetSecretVersion(ctx, ref)
}

type outageRecords struct {
	resource.HostExecutorRepository
	*outage
}

func (r outageRecords) SaveHostExecutor(ctx context.Context, record resource.HostExecutor) (bool, error) {
	if err := r.refuse("executor record"); err != nil {
		return false, err
	}
	return r.HostExecutorRepository.SaveHostExecutor(ctx, record)
}

// breakDatabase puts o in front of everything a run reads before it starts.
func (e *detachedEnv) breakDatabase(o *outage) {
	e.t.Helper()
	authorizer, err := secrets.NewProfileAuthorizer(outageBindings{bindings{e.stores}, o}, secrets.WorkloadDispatcher)
	if err != nil {
		e.t.Fatal(err)
	}
	service, err := secrets.New(outageSecrets{e.stores.Secrets, o}, &secrets.LocalProvider{KeyID: "k", Key: []byte("0123456789abcdef0123456789abcdef")}, authorizer)
	if err != nil {
		e.t.Fatal(err)
	}
	e.connector, err = hostaccess.NewSSHConnector(service, netpolicy.Policy{AllowLoopback: true, AllowedPorts: []uint16{uint16(e.server.Port)}},
		64, 30*time.Second, secrets.WorkloadDispatcher)
	if err != nil {
		e.t.Fatal(err)
	}
	records := outageRecords{any(e.stores.ResourceHosts).(resource.HostExecutorRepository), o}
	e.installer, err = executor.NewInstaller(executortest.Release(e.t), e.connector, records, executortest.Signer(e.t))
	if err != nil {
		e.t.Fatal(err)
	}
	e.hostStore, e.profileStore = outageHosts{e.stores.ResourceHosts, o}, outageProfiles{bindings{e.stores}, o}
}

// A database that is away while a run starts holds the run up; it does not
// fail its hosts, and the command runs once.
func TestDatabaseOutageDoesNotFailAStartingRun(t *testing.T) {
	t.Parallel()
	for _, query := range []string{"host", "access entry", "access entry revision", "credential permission", "credential", "executor record"} {
		for mode, detach := range map[string]bool{"attached": false, "detached": true} {
			t.Run(mode+"/"+query, func(t *testing.T) {
				t.Parallel()
				e := newDetachedEnv(t)
				o := &outage{query: query, left: 3}
				e.breakDatabase(o)
				host := e.hosts(1)[0]
				ran := filepath.Join(e.home, "ran")
				op := e.submitTask(host, resource.ExecTask([]string{"sh", "-c", "echo once >>" + ran}, detach, 60), nil)
				e.start(nil)
				done := e.waitTerminal(op, 60*time.Second)
				if done.Status.State != resource.OperationSucceeded {
					t.Fatalf("run = %s, %+v", done.Status.State, done.Status.Targets[0].Result)
				}
				if !o.over() {
					t.Fatal("the outage was not met")
				}
				if out, err := os.ReadFile(ran); err != nil || strings.Count(string(out), "once") != 1 {
					t.Fatalf("the command ran: %q %v", out, err)
				}
			})
		}
	}
}

func (e *detachedEnv) submitTask(host *resource.Host, task resource.TaskSpec, deadline *time.Time) resource.ID {
	e.t.Helper()
	profile, err := e.stores.ResourceProfiles.GetAccessProfile(e.ctx, 1, e.profile)
	if err != nil {
		e.t.Fatal(err)
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation, DisplayName: host.Metadata.Name,
			AccessProfileID: e.profile, AccessProfileRevision: profile.CurrentRevision}},
		Task: task, Concurrency: 1, Deadline: deadline}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.Operations.CreateOperation(e.ctx, op); err != nil {
		e.t.Fatal(err)
	}
	return op.ID
}

// A run that waits for the database starts nothing after it was cancelled,
// after its deadline or on an access entry that was turned off meanwhile.
func TestAWaitingRunIsStillStopped(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		during func(e *detachedEnv, op resource.ID)
		limit  time.Duration
		state  resource.TargetState
		class  resource.ErrorClass
	}{
		"cancelled": {during: func(e *detachedEnv, op resource.ID) {
			if _, err := e.worker.Cancel(e.ctx, 1, op); err != nil {
				e.t.Error(err)
			}
		}, state: resource.TargetCancelled, class: resource.ErrorClassCancelled},
		"past its deadline": {limit: 3 * time.Second, state: resource.TargetTimedOut, class: resource.ErrorClassOperationDeadlineExceeded},
		"entry turned off": {during: func(e *detachedEnv, _ resource.ID) {
			e.disableProfile()
		}, state: resource.TargetFailed},
	} {
		for mode, detach := range map[string]bool{"attached": false, "detached": true} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				t.Parallel()
				e := newDetachedEnv(t)
				o := &outage{query: "credential", left: 1 << 30}
				e.breakDatabase(o)
				host := e.hosts(1)[0]
				ran := filepath.Join(e.home, "ran")
				var deadline *time.Time
				if tc.limit > 0 {
					at := time.Now().Add(tc.limit)
					deadline = &at
				}
				op := e.submitTask(host, resource.ExecTask([]string{"touch", ran}, detach, 60), deadline)
				e.start(nil)
				e.waitFor("the outage", 20*time.Second, func(*resource.Operation) bool { return o.met() }, op)
				if tc.during != nil {
					tc.during(e, op)
					o.end()
				}
				got := e.waitTerminal(op, 30*time.Second).Status.Targets[0]
				if got.State != tc.state || got.Result == nil || (tc.class != "" && got.Result.ErrorClass != tc.class) {
					t.Fatalf("target = %s %+v, want %s/%s", got.State, got.Result, tc.state, tc.class)
				}
				e.stop()
				if _, err := os.Stat(ran); !os.IsNotExist(err) {
					t.Fatalf("the command ran: %v", err)
				}
			})
		}
	}
}

func (o *outage) met() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.left < 1<<30
}

func (o *outage) end() {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.left = 0
}

func (e *detachedEnv) disableProfile() {
	e.t.Helper()
	profile, err := e.stores.ResourceProfiles.GetAccessProfile(e.ctx, 1, e.profile)
	if err != nil {
		e.t.Error(err)
		return
	}
	revision, err := e.stores.ResourceProfiles.GetAccessProfileRevision(e.ctx, 1, e.profile, profile.CurrentRevision)
	if err != nil {
		e.t.Error(err)
		return
	}
	spec := revision.Spec
	spec.Enabled = false
	if _, err := e.stores.ResourceProfiles.UpdateAccessProfile(e.ctx, resource.UpdateAccessProfileCommand{WorkspaceID: 1, ID: e.profile,
		ExpectedRevision: profile.CurrentRevision, Spec: spec, ActorID: 1, Now: time.Now()}); err != nil {
		e.t.Error(err)
	}
}

// The next attempt of a marked run waits for the database too, and the attempt
// that ran is not repeated because of it.
func TestDatabaseOutageDuringARetryWait(t *testing.T) {
	e := newEnv(t)
	e.outage = &outage{query: "host"}
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 2, BackoffSeconds: 1}, 30, nil, "flaky-1")
	connector := &countingConnector{}
	connector.after = func(*resource.Host) {
		if connector.count("flaky-1") == 1 {
			e.outage.begin(3)
		}
	}
	_, stop := e.start(connector)
	defer stop()
	done := e.await(op.ID, resource.OperationSucceeded)
	if got := connector.count("flaky-1"); got != 2 || done.Status.Targets[0].Attempts != 2 || !e.outage.over() {
		t.Fatalf("ran %d times, attempts %d", got, done.Status.Targets[0].Attempts)
	}
}

func (o *outage) begin(calls int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.left = calls
}

// Facts of an SSH Host are collected once the database is back.
func TestDatabaseOutageDuringSSHFacts(t *testing.T) {
	t.Parallel()
	e := newCapabilityEnv(t)
	zero := 0
	fake := &answeringExecutor{away: 2, reply: agentv1.ExecReply{State: agentv1.ExecStateExited, ExitCode: &zero,
		Output: json.RawMessage(factsOutput(time.Now(), "6.12"))}}
	e.executor, e.outage = fake, &outage{query: "host", left: 2}
	profile, revision, err := resource.NewAccessProfile(1, "ssh", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword, Enabled: true,
		Credential: resource.SecretReference{ID: "secret-1", Version: 1}}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := e.stores.ResourceProfiles.CreateAccessProfile(e.ctx, profile, revision); err != nil {
		t.Fatal(err)
	}
	e.profile, e.revision = profile, revision
	host := e.host("ssh-host", "")
	id := e.submitNamed(agentv1.CapabilitySystemFacts, host)
	e.start()
	if got := target(e.waitTerminal(id), host); got.State != resource.TargetSucceeded {
		t.Fatalf("target %s/%s", got.State, errorClass(got))
	}
	e.stop()
	if len(fake.requests) != 1 {
		t.Fatalf("sent %d requests", len(fake.requests))
	}
}
