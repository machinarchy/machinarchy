package controlmanager_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

const dispatchTTL = 200 * time.Millisecond

// remote counts what reached the hosts, across dispatcher instances.
type remote struct {
	mu   sync.Mutex
	runs map[resource.ID]int
}

func (r *remote) run(host resource.ID) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.runs == nil {
		r.runs = map[resource.ID]int{}
	}
	r.runs[host]++
}

// fakeDispatcher stands for one dispatcher process; start is what it does
// with a committed attempt before it dies or finishes.
type fakeDispatcher struct {
	id      string
	start   func(resource.Dispatch)
	mu      sync.Mutex
	started []resource.Dispatch
	cancels int
}

func (f *fakeDispatcher) DispatcherID() string { return f.id }
func (f *fakeDispatcher) Reserve(*resource.Operation) (resource.DispatchSlot, bool) {
	return f, true
}
func (f *fakeDispatcher) Release() {}
func (f *fakeDispatcher) Enqueue(context.Context, *resource.Operation, resource.OperationTargetSpec) (bool, error) {
	return false, nil
}
func (f *fakeDispatcher) Start(d resource.Dispatch) {
	f.mu.Lock()
	f.started = append(f.started, d)
	f.mu.Unlock()
	if f.start != nil {
		f.start(d)
	}
}
func (f *fakeDispatcher) CancelOperation(context.Context, resource.OperationKey) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancels++
}
func (f *fakeDispatcher) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.started)
}

type dispatchEnv struct {
	t       *testing.T
	stores  *store.Stores
	profile *resource.AccessProfile
	rev     resource.AccessProfileRevision
	policy  domain.ExecutionPolicy
}

func newDispatchEnv(t *testing.T, engine string) *dispatchEnv {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	config := store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "d.db"),
		EncryptionSecret: "dispatch-test-key-material-that-is-long-enough"}
	sqlitetest.Seed(t, config.SQLitePath)
	if engine == store.EnginePostgres {
		config = store.Config{Engine: engine, PostgresURL: pgtest.URL(t), EncryptionSecret: config.EncryptionSecret,
			MaxOpenConns: 8, MaxIdleConns: 4}
	}
	stores, err := store.Open(context.Background(), config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = stores.Close() })
	profile, rev, err := resource.NewAccessProfile(1, "deploy", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy",
		Authentication: resource.AuthenticationPassword, Credential: resource.SecretReference{ID: "s", Version: 1}, Enabled: true}, 1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := stores.ResourceProfiles.CreateAccessProfile(context.Background(), profile, rev); err != nil {
		t.Fatal(err)
	}
	return &dispatchEnv{t: t, stores: stores, profile: profile, rev: rev, policy: domain.ExecutionPolicy{Enabled: true, AllowAny: true}}
}

// operation builds an unsaved Operation on new hosts.
func (e *dispatchEnv) operation(hosts int, edit func(*resource.OperationSpec)) *resource.Operation {
	e.t.Helper()
	spec := resource.OperationSpec{Task: resource.ExecTask([]string{"uptime"}, false, 60), Concurrency: 1}
	for range hosts {
		id, err := resource.NewResourceID()
		if err != nil {
			e.t.Fatal(err)
		}
		name := "h-" + string(id)[len(id)-12:]
		host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{AccessProfileID: e.profile.ID,
			AccessTarget: resource.HostAccessTarget{Endpoint: name + ":22"}}, time.Now())
		if err != nil {
			e.t.Fatal(err)
		}
		if err := e.stores.ResourceHosts.CreateHost(context.Background(), host); err != nil {
			e.t.Fatal(err)
		}
		spec.Targets = append(spec.Targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: name, AccessProfileID: e.profile.ID, AccessProfileRevision: e.rev.Revision})
	}
	if edit != nil {
		edit(&spec)
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, spec, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	return op
}

func (e *dispatchEnv) submit(hosts int, edit func(*resource.OperationSpec)) *resource.Operation {
	e.t.Helper()
	op := e.operation(hosts, edit)
	if err := e.stores.Operations.CreateOperation(context.Background(), op); err != nil {
		e.t.Fatal(err)
	}
	return op
}

func (e *dispatchEnv) repository() resource.DispatchRepository {
	return e.stores.Operations.(resource.DispatchRepository)
}

// controller is one controller-manager replica.
func (e *dispatchEnv) controller(dispatcher resource.Dispatcher) *controlmanager.OperationController {
	e.t.Helper()
	operations, ok := e.stores.Operations.(interface {
		resource.OperationStore
		resource.DispatchRepository
		resource.OperationApprovalRepository
	})
	if !ok {
		e.t.Fatal("the operation store does not support dispatch")
	}
	controller, err := controlmanager.NewOperationController(controlmanager.OperationControllerDependencies{
		Operations: operations, Dispatcher: dispatcher, ExecutionPolicy: func() domain.ExecutionPolicy { return e.policy },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), LeaseTTL: dispatchTTL})
	if err != nil {
		e.t.Fatal(err)
	}
	return controller
}

func (e *dispatchEnv) step(c *controlmanager.OperationController, op *resource.Operation) {
	e.t.Helper()
	if _, err := c.Reconcile(context.Background(), controlmanager.ResourceKey{Kind: controlmanager.OperationResourceKind,
		WorkspaceID: op.WorkspaceID, ID: string(op.ID)}); err != nil {
		e.t.Error(err)
	}
}

func (e *dispatchEnv) load(op *resource.Operation) *resource.Operation {
	e.t.Helper()
	loaded, err := e.stores.Operations.GetOperation(context.Background(), op.WorkspaceID, op.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	return loaded
}

func (e *dispatchEnv) complete(d resource.Dispatch, attempt int) error {
	return e.repository().CompleteTargetAttempt(context.Background(), resource.CompleteTargetAttemptCommand{
		WorkspaceID: d.Operation.WorkspaceID,
		OperationID: d.Operation.ID,
		HostID:      d.Target.HostID,
		Attempt:     attempt,
		State:       resource.TargetSucceeded,
		Result:      &resource.TargetResult{},
	})
}

func reason(op *resource.Operation) string {
	if len(op.Status.Conditions) == 0 {
		return ""
	}
	return op.Status.Conditions[0].Reason
}

// A dispatcher killed at any of the three points leaves a command that ran at
// most once, a defined state and a finished Operation.
func TestCrashedDispatchIsNeverRepeated(t *testing.T) {
	for _, tc := range []struct {
		name      string
		remote    bool // the command reached the host
		result    bool // its outcome was written
		runs      int
		state     resource.OperationState
		first     resource.TargetState
		second    resource.TargetState
		condition string
	}{
		{name: "after the Running commit", state: resource.OperationInterrupted, first: resource.TargetInterrupted,
			second: resource.TargetInterrupted, condition: string(resource.ErrorClassDispatchLost)},
		{name: "after the remote call", remote: true, runs: 1, state: resource.OperationInterrupted, first: resource.TargetInterrupted,
			second: resource.TargetInterrupted, condition: string(resource.ErrorClassDispatchLost)},
		{name: "after the result write", remote: true, result: true, runs: 1, state: resource.OperationSucceeded,
			first: resource.TargetSucceeded, second: resource.TargetSucceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newDispatchEnv(t, store.EngineSQLite)
			hosts := 2
			if tc.result {
				hosts = 1 // nothing left to dispatch: only finishing remains
				tc.second = ""
			}
			op := e.submit(hosts, nil)
			hostsRan := &remote{}
			dying := &fakeDispatcher{id: "dying", start: func(d resource.Dispatch) {
				if tc.remote {
					hostsRan.run(d.Target.HostID)
				}
				if tc.result {
					if err := e.complete(d, d.Attempt); err != nil {
						t.Error(err)
					}
				}
			}}
			e.step(e.controller(dying), op)
			if dying.count() != 1 {
				t.Fatalf("dispatched %d targets, want 1", dying.count())
			}

			next := &fakeDispatcher{id: "next", start: func(d resource.Dispatch) { hostsRan.run(d.Target.HostID) }}
			restarted := e.controller(next)
			if !tc.result {
				e.step(restarted, op)
				if got := e.load(op).Status.State; next.count() != 0 || got != resource.OperationRunning {
					t.Fatalf("a live lease was not respected: %d dispatches, %s", next.count(), got)
				}
				time.Sleep(2 * dispatchTTL)
			}
			e.step(restarted, op)

			done := e.load(op)
			if done.Status.State != tc.state || reason(done) != tc.condition {
				t.Fatalf("operation = %s %q", done.Status.State, reason(done))
			}
			states := map[resource.TargetState]int{}
			for _, target := range done.Status.Targets {
				states[target.State]++
			}
			want := map[resource.TargetState]int{tc.first: 1}
			if tc.second != "" {
				want[tc.second]++
			}
			for state, n := range want {
				if states[state] != n {
					t.Fatalf("target states = %v, want %v", states, want)
				}
			}
			total := 0
			for _, n := range hostsRan.runs {
				total += n
			}
			if total != tc.runs || next.count() != 0 {
				t.Fatalf("runs = %d (want %d), re-dispatches = %d", total, tc.runs, next.count())
			}
			// The dead dispatcher's late result changes nothing.
			if err := e.complete(dying.started[0], 1); !errors.Is(err, resource.ErrOperationFinished) {
				t.Fatalf("late result = %v", err)
			}
		})
	}
}

// Two replicas racing over the same Operations dispatch each target once.
func TestTwoReplicasDispatchATargetOnce(t *testing.T) {
	for _, engine := range []string{store.EngineSQLite, store.EnginePostgres} {
		t.Run(engine, func(t *testing.T) {
			e := newDispatchEnv(t, engine)
			op := e.submit(8, func(spec *resource.OperationSpec) { spec.Concurrency = 8 })
			a, b := &fakeDispatcher{id: "a"}, &fakeDispatcher{id: "b"}
			var done sync.WaitGroup
			for _, c := range []*controlmanager.OperationController{e.controller(a), e.controller(b)} {
				done.Go(func() {
					for range 10 {
						// A losing writer may see a busy database; it retries.
						_, _ = c.Reconcile(context.Background(), controlmanager.ResourceKey{Kind: controlmanager.OperationResourceKind,
							WorkspaceID: op.WorkspaceID, ID: string(op.ID)})
					}
				})
			}
			done.Wait()
			seen := map[resource.ID]int{}
			for _, d := range append(append([]resource.Dispatch{}, a.started...), b.started...) {
				seen[d.Target.HostID]++
			}
			if len(seen) != 8 || a.count()+b.count() != 8 {
				t.Fatalf("dispatched %d times over %d targets, want 8 over 8", a.count()+b.count(), len(seen))
			}
		})
	}
}

// A result is accepted only for the current attempt; only a run marked for
// retry can move to a further one.
func TestStaleAttemptResultIsRefused(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	op := e.submit(1, func(spec *resource.OperationSpec) {
		spec.Retry = &resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 1}
	})
	dispatcher := &fakeDispatcher{id: "a"}
	e.step(e.controller(dispatcher), op)
	d := dispatcher.started[0]
	if err := e.complete(d, 2); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("a future attempt = %v", err)
	}
	attempts := e.stores.Operations.(resource.TargetAttemptRepository)
	if err := attempts.SetTargetAttempts(context.Background(), 1, op.ID, d.Target.HostID, 2); err != nil {
		t.Fatal(err)
	}
	if err := e.complete(d, 1); !errors.Is(err, resource.ErrOperationFinished) {
		t.Fatalf("the superseded attempt = %v", err)
	}
	if err := e.complete(d, 2); err != nil {
		t.Fatal(err)
	}
}

// A recorded detached launch is the poller's to report: the lease running out
// does not mark it lost, and it is not launched again.
func TestExternalTargetIsNotExpired(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	op := e.submit(1, func(spec *resource.OperationSpec) { spec.Task = resource.ExecTask([]string{"uptime"}, true, 60) })
	dispatcher := &fakeDispatcher{id: "a"}
	controller := e.controller(dispatcher)
	e.step(controller, op)
	launches := e.stores.Operations.(interface {
		RecordTargetLaunch(context.Context, domain.WorkspaceID, resource.ID, resource.ID, resource.LaunchHandle) error
	})
	if err := launches.RecordTargetLaunch(context.Background(), 1, op.ID, dispatcher.started[0].Target.HostID,
		resource.LaunchHandle{Endpoint: "h:22", LaunchedAt: time.Now(), Deadline: time.Now().Add(time.Minute), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * dispatchTTL)
	e.step(controller, op)
	if got := e.load(op); got.Status.Targets[0].State != resource.TargetRunning || dispatcher.count() != 1 {
		t.Fatalf("target = %s after %d dispatches", got.Status.Targets[0].State, dispatcher.count())
	}
}

// A launched detached target still counts against the concurrency until it is
// final, so --concurrency 1 never has two hosts running together.
func TestDetachedConcurrencyCountsUntilFinal(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	op := e.submit(3, func(spec *resource.OperationSpec) { spec.Task = resource.ExecTask([]string{"uptime"}, true, 60) })
	dispatcher := &fakeDispatcher{id: "a"}
	controller := e.controller(dispatcher)
	e.step(controller, op)
	launches := e.stores.Operations.(interface {
		RecordTargetLaunch(context.Context, domain.WorkspaceID, resource.ID, resource.ID, resource.LaunchHandle) error
	})
	first := dispatcher.started[0].Target.HostID
	if err := launches.RecordTargetLaunch(context.Background(), 1, op.ID, first,
		resource.LaunchHandle{Endpoint: "h:22", LaunchedAt: time.Now(), Deadline: time.Now().Add(time.Minute), Attempt: 1}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * dispatchTTL)
	e.step(controller, op)
	e.step(controller, op)
	if dispatcher.count() != 1 {
		t.Fatalf("%d hosts started while the first launch is still running", dispatcher.count())
	}
}

func TestCancelDuringDispatch(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	op := e.submit(2, nil)
	dispatcher := &fakeDispatcher{id: "a"}
	controller := e.controller(dispatcher)
	// The controller's clock stands still until the lease is to end, so a slow
	// machine cannot end it earlier.
	now := time.Now()
	controller.SetClock(func() time.Time { return now })
	e.step(controller, op)
	running := e.load(op)
	expected := running.Revision
	if err := running.RequestCancel(now); err != nil {
		t.Fatal(err)
	}
	if err := e.stores.Operations.UpdateOperation(context.Background(), running, expected); err != nil {
		t.Fatal(err)
	}
	e.step(controller, op)
	if got := e.load(op); got.Status.State != resource.OperationCancelRequested || dispatcher.cancels == 0 || dispatcher.count() != 1 {
		t.Fatalf("operation = %s, cancels = %d, dispatches = %d", got.Status.State, dispatcher.cancels, dispatcher.count())
	}
	now = now.Add(2 * dispatchTTL) // the dispatcher never confirms
	e.step(controller, op)
	if got := e.load(op); got.Status.State != resource.OperationCancelled || dispatcher.count() != 1 {
		t.Fatalf("operation = %s after %d dispatches", got.Status.State, dispatcher.count())
	}
}

func TestDeadlineAndPolicyStopDispatch(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	dispatcher := &fakeDispatcher{id: "a"}
	controller := e.controller(dispatcher)

	past := time.Now().Add(-time.Second)
	late := e.operation(1, nil)
	late.Spec.Deadline = &past
	if err := e.stores.Operations.CreateOperation(context.Background(), late); err != nil {
		t.Fatal(err)
	}
	e.step(controller, late)
	if got := e.load(late); got.Status.State != resource.OperationTimedOut {
		t.Fatalf("queued past its deadline = %s", got.Status.State)
	}

	// The controller's clock is moved past the deadline, so a slow machine
	// cannot reach it before the first dispatch.
	soon := time.Now().Add(time.Hour)
	cut := e.operation(2, nil)
	cut.Spec.Deadline = &soon
	if err := e.stores.Operations.CreateOperation(context.Background(), cut); err != nil {
		t.Fatal(err)
	}
	e.step(controller, cut)
	if got := e.load(cut); got.Status.State != resource.OperationRunning || dispatcher.count() != 1 {
		t.Fatalf("running before its deadline = %s %q, %d dispatches", got.Status.State, reason(got), dispatcher.count())
	}
	controller.SetClock(func() time.Time { return soon.Add(time.Second) })
	if err := e.complete(dispatcher.started[0], 1); err != nil {
		t.Fatal(err)
	}
	e.step(controller, cut)
	if got := e.load(cut); got.Status.State != resource.OperationTimedOut || reason(got) != "operation_deadline_exceeded" || dispatcher.count() != 1 {
		t.Fatalf("running past its deadline = %s %q, %d dispatches", got.Status.State, reason(got), dispatcher.count())
	}

	e.policy = domain.ExecutionPolicy{}
	denied := e.submit(1, nil)
	e.step(controller, denied)
	e.step(controller, denied)
	if got := e.load(denied); got.Status.State != resource.OperationFailed || reason(got) != "execution_denied" || dispatcher.count() != 1 {
		t.Fatalf("denied = %s %q, %d dispatches", got.Status.State, reason(got), dispatcher.count())
	}
}

func TestControllerExpiresApproval(t *testing.T) {
	e := newDispatchEnv(t, store.EngineSQLite)
	dispatcher := &fakeDispatcher{id: "a"}
	controller := e.controller(dispatcher)
	waiting := func(expires time.Time) *resource.Operation {
		op := e.operation(1, nil)
		if err := op.RequireApproval(expires); err != nil {
			t.Fatal(err)
		}
		if err := e.stores.Operations.CreateOperation(context.Background(), op); err != nil {
			t.Fatal(err)
		}
		e.step(controller, op)
		return e.load(op)
	}
	if got := waiting(time.Now().Add(time.Hour)); got.Status.State != resource.OperationPendingApproval {
		t.Fatalf("open window = %s", got.Status.State)
	}
	got := waiting(time.Now().Add(-time.Second))
	if got.Status.State != resource.OperationCancelled || got.Status.Approval.Decision != resource.ApprovalExpired || dispatcher.count() != 0 {
		t.Fatalf("closed window = %s %+v, %d dispatches", got.Status.State, got.Status.Approval, dispatcher.count())
	}
}
