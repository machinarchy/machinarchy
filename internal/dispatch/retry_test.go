package dispatch_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/operationstest"
)

// countingConnector fails by host name and counts the executions per host.
// The part of the name before "-" picks the failure; "flaky" succeeds from the
// second execution.
type countingConnector struct {
	scriptedConnector
	mu    sync.Mutex
	calls map[string]int
	// after runs after each execution, outside the lock.
	after func(host *resource.Host)
}

func (c *countingConnector) count(name string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls[name]
}

func (c *countingConnector) Execute(ctx context.Context, host *resource.Host, _ *resource.AccessProfileRevision, _ string, _ []string) (executortest.Result, error) {
	c.mu.Lock()
	if c.calls == nil {
		c.calls = map[string]int{}
	}
	c.calls[host.Metadata.Name]++
	call := c.calls[host.Metadata.Name]
	c.mu.Unlock()
	if c.after != nil {
		defer c.after(host)
	}
	kind, _, _ := strings.Cut(host.Metadata.Name, "-")
	failures := map[string]error{
		"refused": hostaccess.ErrRefused, "capacity": hostaccess.ErrCapacity, "connection": hostaccess.ErrConnection,
		"sshtimeout": hostaccess.ErrTimeout, "hostkey": hostaccess.ErrHostKey, "auth": hostaccess.ErrAuth,
		"dnsname": hostaccess.ErrNameUnknown, "denied": domain.ErrTargetNotAllowed, "unavailable": hostaccess.ErrUnavailable, "unknown": errors.New("something else"),
	}
	if err := failures[kind]; err != nil {
		return executortest.Result{}, fmt.Errorf("execute: %w", err)
	}
	switch kind {
	case "ok":
		return executortest.Result{Stdout: "ok"}, nil
	case "flaky":
		if call > 1 {
			return executortest.Result{Stdout: "second"}, nil
		}
		return executortest.Result{Stdout: "first", ExitCode: 1}, nil
	case "hang":
		<-ctx.Done()
		return executortest.Result{}, ctx.Err()
	default:
		return executortest.Result{Stdout: fmt.Sprintf("attempt %d", call), ExitCode: 2}, nil
	}
}

func (e *env) submitRetry(retry *resource.RetrySpec, timeout int, deadline *time.Time, names ...string) *resource.Operation {
	e.t.Helper()
	var targets []resource.OperationTargetSpec
	for _, name := range names {
		host, err := resource.NewHost(1, 0, name, nil, resource.HostSpec{AccessProfileID: e.profile.ID,
			AccessTarget: resource.HostAccessTarget{Endpoint: name + ":22"}}, time.Now())
		if err != nil {
			e.t.Fatal(err)
		}
		if err := e.stores.ResourceHosts.CreateHost(context.Background(), host); err != nil {
			e.t.Fatal(err)
		}
		targets = append(targets, resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation,
			DisplayName: name, AccessProfileID: e.profile.ID, AccessProfileRevision: e.rev.Revision})
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{Targets: targets, Deadline: deadline,
		Task: resource.ExecTask([]string{"uptime"}, false, timeout), Concurrency: 20, Retry: retry}, time.Now())
	if err != nil {
		e.t.Fatal(err)
	}
	if err := e.stores.Operations.CreateOperation(context.Background(), op); err != nil {
		e.t.Fatal(err)
	}
	return op
}

// programConnector is a connector whose runs it answers itself.
type programConnector interface {
	hostaccess.HostConnector
	executortest.Program
}

func (e *env) start(connector programConnector) (*dispatch.Dispatcher, func()) {
	e.t.Helper()
	hosts := resource.HostRepository(e.stores.ResourceHosts)
	if e.outage != nil {
		hosts = outageHosts{hosts, e.outage}
	}
	stack, err := operationstest.Start(dispatch.Dependencies{Operations: e.stores.Operations,
		Hosts: hosts, Profiles: e.stores.ResourceProfiles, Connector: connector, Executor: executortest.Scripted{Program: connector},
		ExecutionPolicy: func() domain.ExecutionPolicy { return e.policy },
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil))}, 2)
	if err != nil {
		e.t.Fatal(err)
	}
	return stack.Worker, stack.Stop
}

func byName(op *resource.Operation) map[string]resource.OperationTarget {
	targets := map[string]resource.OperationTarget{}
	for _, target := range op.Status.Targets {
		targets[target.Spec.DisplayName] = target
	}
	return targets
}

var everyFailure = []string{"refused-1", "dnsname-1", "capacity-1", "connection-1", "sshtimeout-1", "exit-1", "hang-1",
	"hostkey-1", "auth-1", "denied-1", "unavailable-1", "unknown-1", "ok-1"}

func TestUnmarkedRunsExecuteOnce(t *testing.T) {
	e := newEnv(t)
	op := e.submitRetry(nil, 1, nil, everyFailure...)
	connector := &countingConnector{}
	_, stop := e.start(connector)
	defer stop()
	done := e.await(op.ID, resource.OperationPartiallySucceeded)
	for name, target := range byName(done) {
		if got := connector.count(name); got != 1 || target.Attempts != 0 {
			t.Errorf("%s ran %d times, attempts %d", name, got, target.Attempts)
		}
	}
}

func TestMarkedRunsRetryOnlyTransientFailures(t *testing.T) {
	e := newEnv(t)
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 2, BackoffSeconds: 1}, 1, nil, append([]string{"flaky-1"}, everyFailure...)...)
	connector := &countingConnector{}
	_, stop := e.start(connector)
	defer stop()
	done := e.await(op.ID, resource.OperationPartiallySucceeded)
	targets := byName(done)
	want := map[string]int{"refused-1": 2, "dnsname-1": 2, "capacity-1": 2, "connection-1": 2, "sshtimeout-1": 2, "exit-1": 2, "hang-1": 2, "flaky-1": 2,
		"hostkey-1": 1, "auth-1": 1, "denied-1": 1, "unavailable-1": 1, "unknown-1": 1, "ok-1": 1}
	for name, n := range want {
		if got := connector.count(name); got != n || targets[name].Attempts != n {
			t.Errorf("%s ran %d times, attempts %d, want %d", name, got, targets[name].Attempts, n)
		}
	}
	if name := targets["dnsname-1"]; name.State != resource.TargetFailed || name.Result.ErrorClass != resource.ErrorClassHostNameNotResolved {
		t.Errorf("unknown name = %s %+v", name.State, name.Result)
	}
	if flaky := targets["flaky-1"]; flaky.State != resource.TargetSucceeded || flaky.Result.Stdout != "second" {
		t.Errorf("flaky = %s %+v", flaky.State, flaky.Result)
	}
	if exit := targets["exit-1"]; exit.State != resource.TargetFailed || exit.Result.Stdout != "attempt 2" {
		t.Errorf("exit = %s %+v, want the last attempt's output", exit.State, exit.Result)
	}
	if hung := targets["hang-1"]; hung.State != resource.TargetTimedOut {
		t.Errorf("hung = %s", hung.State)
	}
}

// awaitFirstAttempt blocks until the host ran once, so the worker is waiting.
func awaitFirstAttempt(t *testing.T, c *countingConnector, name string) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); c.count(name) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the program never ran")
		}
	}
	time.Sleep(300 * time.Millisecond)
}

func TestCancelDuringARetryWait(t *testing.T) {
	for _, fromAnotherProcess := range []bool{false, true} {
		e := newEnv(t)
		op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 300}, 30, nil, "exit-1")
		connector := &countingConnector{}
		worker, stop := e.start(connector)
		awaitFirstAttempt(t, connector, "exit-1")
		if fromAnotherProcess {
			// Another process only writes the request; the worker polls for it.
			current, err := e.stores.Operations.GetOperation(context.Background(), 1, op.ID)
			if err != nil {
				t.Fatal(err)
			}
			revision := current.Revision
			if err := current.RequestCancel(time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := e.stores.Operations.UpdateOperation(context.Background(), current, revision); err != nil {
				t.Fatal(err)
			}
		} else if _, err := worker.Cancel(context.Background(), 1, op.ID); err != nil {
			t.Fatal(err)
		}
		done := e.await(op.ID, resource.OperationCancelled)
		stop()
		// The first try had ended: its result stays, and no other one starts.
		target := done.Status.Targets[0]
		if got := connector.count("exit-1"); got != 1 || target.State != resource.TargetFailed || target.Result.Stdout != "attempt 1" ||
			target.Result.ExitCode == nil || *target.Result.ExitCode != 2 {
			t.Fatalf("ran %d times, target %s %+v", got, target.State, target.Result)
		}
	}
}

// A try that did not end the program leaves nothing to keep.
func TestCancelDuringARetryWaitAfterAConnectionFailure(t *testing.T) {
	e := newEnv(t)
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 300}, 30, nil, "refused-1")
	connector := &countingConnector{}
	worker, stop := e.start(connector)
	defer stop()
	awaitFirstAttempt(t, connector, "refused-1")
	if _, err := worker.Cancel(context.Background(), 1, op.ID); err != nil {
		t.Fatal(err)
	}
	target := e.await(op.ID, resource.OperationCancelled).Status.Targets[0]
	if got := connector.count("refused-1"); got != 1 || target.State != resource.TargetCancelled || target.Result.ErrorClass != resource.ErrorClassCancelled {
		t.Fatalf("ran %d times, target %s %+v", got, target.State, target.Result)
	}
}

// cancellingConnector asks for a cancel of the run while the program runs. The
// program then ends by itself, or waits for the cancel to reach it.
type cancellingConnector struct {
	scriptedConnector
	cancel func()
}

func (c *cancellingConnector) Execute(ctx context.Context, host *resource.Host, _ *resource.AccessProfileRevision, _ string, _ []string) (executortest.Result, error) {
	kind, _, _ := strings.Cut(host.Metadata.Name, "-")
	c.cancel()
	switch kind {
	case "ended":
		return executortest.Result{Stdout: "all done"}, nil
	case "failed":
		return executortest.Result{Stderr: "boom", ExitCode: 3}, nil
	}
	<-ctx.Done()
	return executortest.Result{}, ctx.Err()
}

// A cancel does not hide the result of a program that had ended; the run still
// counts as cancelled.
func TestACancelKeepsTheResultOfAnEndedProgram(t *testing.T) {
	e := newEnv(t)
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 1}, 30, nil, "ended-1", "failed-1", "running-1")
	var all sync.WaitGroup
	all.Add(3)
	var once sync.Once
	connector := &cancellingConnector{cancel: func() {
		all.Done() // every program has started before the run is cancelled
		all.Wait()
		once.Do(func() {
			current, err := e.stores.Operations.GetOperation(context.Background(), 1, op.ID)
			if err == nil {
				revision := current.Revision
				if err = current.RequestCancel(time.Now()); err == nil {
					err = e.stores.Operations.UpdateOperation(context.Background(), current, revision)
				}
			}
			if err != nil {
				t.Errorf("request the cancel: %v", err)
			}
		})
	}}
	_, stop := e.start(connector)
	defer stop()
	targets := byName(e.await(op.ID, resource.OperationCancelled))
	if got := targets["ended-1"]; got.State != resource.TargetSucceeded || got.Result.Stdout != "all done" || *got.Result.ExitCode != 0 || got.Attempts != 1 {
		t.Errorf("ended = %s %+v", got.State, got.Result)
	}
	if got := targets["failed-1"]; got.State != resource.TargetFailed || got.Result.Stderr != "boom" || *got.Result.ExitCode != 3 || got.Attempts != 1 {
		t.Errorf("failed = %s %+v, attempts %d", got.State, got.Result, got.Attempts)
	}
	if got := targets["running-1"]; got.State != resource.TargetCancelled || got.Result.ErrorClass != resource.ErrorClassCancelled {
		t.Errorf("running = %s %+v", got.State, got.Result)
	}
}

func TestNoAttemptStartsAfterTheDeadline(t *testing.T) {
	e := newEnv(t)
	deadline := time.Now().Add(30 * time.Second)
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 5, BackoffSeconds: 60}, 30, &deadline, "exit-1")
	connector := &countingConnector{}
	_, stop := e.start(connector)
	defer stop()
	e.await(op.ID, resource.OperationFailed)
	if got := connector.count("exit-1"); got != 1 {
		t.Fatalf("ran %d times", got)
	}
}

func TestChangedHostOrDisabledProfileStopRetries(t *testing.T) {
	for name, change := range map[string]func(t *testing.T, e *env, host *resource.Host){
		"host changed": func(t *testing.T, e *env, host *resource.Host) {
			spec := host.Spec
			spec.AccessTarget.Endpoint = "elsewhere:22"
			if err := e.stores.ResourceHosts.UpdateHostSpec(context.Background(), resource.UpdateHostSpecCommand{
				WorkspaceID:        1,
				ID:                 host.Metadata.ID,
				ExpectedRevision:   host.Metadata.Revision,
				ExpectedGeneration: host.Metadata.Generation,
				Spec:               spec,
				Now:                time.Now(),
			}); err != nil {
				t.Error(err)
			}
		},
		"profile disabled": func(t *testing.T, e *env, _ *resource.Host) {
			spec := e.rev.Spec
			spec.Enabled = false
			if _, err := e.stores.ResourceProfiles.UpdateAccessProfile(context.Background(), resource.UpdateAccessProfileCommand{
				WorkspaceID:      1,
				ID:               e.profile.ID,
				ExpectedRevision: e.profile.CurrentRevision,
				Spec:             spec,
				ActorID:          1,
				Now:              time.Now(),
			}); err != nil {
				t.Error(err)
			}
		},
		"execution disabled": func(_ *testing.T, e *env, _ *resource.Host) { e.policy = domain.ExecutionPolicy{} },
	} {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t)
			op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 1}, 30, nil, "exit-1")
			var once sync.Once
			connector := &countingConnector{}
			connector.after = func(host *resource.Host) { once.Do(func() { change(t, e, host) }) }
			_, stop := e.start(connector)
			defer stop()
			done := e.await(op.ID, resource.OperationFailed)
			if got := connector.count("exit-1"); got != 1 || done.Status.Targets[0].Attempts != 1 {
				t.Fatalf("ran %d times, attempts %d", got, done.Status.Targets[0].Attempts)
			}
			if result := done.Status.Targets[0].Result; result == nil || result.Stdout != "attempt 1" {
				t.Fatalf("result = %+v, want the attempt that ran", result)
			}
		})
	}
}

func TestStoppedWorkerStartsNoFurtherAttempt(t *testing.T) {
	e := newEnv(t)
	op := e.submitRetry(&resource.RetrySpec{MaxAttempts: 3, BackoffSeconds: 300}, 30, nil, "exit-1")
	connector := &countingConnector{}
	_, stop := e.start(connector)
	awaitFirstAttempt(t, connector, "exit-1")
	stop()
	done := e.await(op.ID, resource.OperationInterrupted)
	if got := connector.count("exit-1"); got != 1 || done.Status.Targets[0].State != resource.TargetInterrupted || done.Status.Targets[0].Attempts != 1 {
		t.Fatalf("ran %d times, target %+v", got, done.Status.Targets[0])
	}
	// A new worker does not resume it.
	_, stopAgain := e.start(connector)
	time.Sleep(time.Second)
	stopAgain()
	if got := connector.count("exit-1"); got != 1 {
		t.Fatalf("ran %d times after a restart", got)
	}
}
