package dispatch_test

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/operationstest"
)

// oneSlot is an executor with a single SSH slot, which the test may hold.
type oneSlot struct {
	executortest.Scripted
	slots chan struct{}
	execs atomic.Int32

	mu   sync.Mutex
	left time.Duration // what was left of the time limit at the last Exec
}

func newOneSlot() *oneSlot {
	return &oneSlot{Scripted: executortest.Scripted{Program: scriptedConnector{}}, slots: make(chan struct{}, 1)}
}

func (o *oneSlot) ReserveSlot(ctx context.Context) (func(context.Context) context.Context, func(), error) {
	select {
	case o.slots <- struct{}{}:
		return func(parent context.Context) context.Context { return parent }, func() { <-o.slots }, nil
	case <-ctx.Done():
		return nil, nil, resource.ErrHostAccessCapacity
	}
}

func (o *oneSlot) Exec(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest) (agentv1.ExecReply, error) {
	o.execs.Add(1)
	if deadline, ok := ctx.Deadline(); ok {
		o.mu.Lock()
		o.left = time.Until(deadline)
		o.mu.Unlock()
	}
	return o.Scripted.Exec(ctx, host, profile, operationID, request)
}

func (e *env) startWith(executor *oneSlot) (*dispatch.Dispatcher, func()) {
	e.t.Helper()
	stack, err := operationstest.Start(dispatch.Dependencies{Operations: e.stores.Operations,
		Hosts: e.stores.ResourceHosts, Profiles: e.stores.ResourceProfiles, Connector: scriptedConnector{}, Executor: executor,
		ExecutionPolicy: func() domain.ExecutionPolicy { return e.policy },
		Logger:          slog.New(slog.NewTextHandler(io.Discard, nil))}, 2)
	if err != nil {
		e.t.Fatal(err)
	}
	return stack.Worker, stack.Stop
}

// Waiting for a free slot is not running: the time limit starts with the slot
// (111.6). The wait here is longer than the whole limit of one second.
func TestWaitingForASlotDoesNotUseTheTimeLimit(t *testing.T) {
	e := newEnv(t)
	executor := newOneSlot()
	executor.slots <- struct{}{}
	op := e.submit(1, "ok-1")
	_, stop := e.startWith(executor)
	defer stop()
	e.await(op.ID, resource.OperationRunning)
	time.Sleep(2 * time.Second)
	if got := executor.execs.Load(); got != 0 {
		t.Fatalf("ran %d times without a slot", got)
	}
	<-executor.slots
	e.await(op.ID, resource.OperationSucceeded)
	executor.mu.Lock()
	defer executor.mu.Unlock()
	// One second for the program and twenty for its reply.
	if executor.left < 20*time.Second {
		t.Fatalf("%v left at the start", executor.left)
	}
}

// The Operation's own deadline and a cancel still end the wait, and nothing
// was started.
func TestWaitingForASlotStillEnds(t *testing.T) {
	t.Run("at the deadline", func(t *testing.T) {
		e := newEnv(t)
		executor := newOneSlot()
		executor.slots <- struct{}{}
		deadline := time.Now().Add(3 * time.Second)
		op := e.submitRetry(nil, 1, &deadline, "ok-1")
		_, stop := e.startWith(executor)
		defer stop()
		done := e.await(op.ID, resource.OperationFailed)
		target := done.Status.Targets[0]
		if executor.execs.Load() != 0 || target.State != resource.TargetTimedOut || target.Result == nil ||
			target.Result.ErrorClass != resource.ErrorClassOperationDeadlineExceeded {
			t.Fatalf("ran %d times, target %s %+v", executor.execs.Load(), target.State, target.Result)
		}
	})
	t.Run("on cancel", func(t *testing.T) {
		e := newEnv(t)
		executor := newOneSlot()
		executor.slots <- struct{}{}
		op := e.submit(30, "ok-1")
		worker, stop := e.startWith(executor)
		defer stop()
		e.await(op.ID, resource.OperationRunning)
		if _, err := worker.Cancel(context.Background(), 1, op.ID); err != nil {
			t.Fatal(err)
		}
		done := e.await(op.ID, resource.OperationCancelled)
		if executor.execs.Load() != 0 || done.Status.Targets[0].State != resource.TargetCancelled {
			t.Fatalf("ran %d times, target %s", executor.execs.Load(), done.Status.Targets[0].State)
		}
	})
}
