package dispatch

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
)

// panickingStore panics while a target is set up (simulating a bug outside
// the connector) and records the outcome the worker then reports.
type panickingStore struct {
	resource.OperationStore
	resource.DispatchRepository
	mu     sync.Mutex
	state  resource.TargetState
	result *resource.TargetResult
}

func (p *panickingStore) GetOperationState(context.Context, int, resource.ID) (resource.OperationState, error) {
	panic("store bug")
}

func (p *panickingStore) UpdateOperationTarget(_ context.Context, _ int, _, _ resource.ID, state resource.TargetState, result *resource.TargetResult) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.state, p.result = state, result
	return nil
}

type stubHosts struct{ resource.HostRepository }
type stubProfiles struct{}

func (stubProfiles) GetAccessProfile(context.Context, int, resource.ID) (*resource.AccessProfile, error) {
	return nil, resource.ErrAccessProfileNotFound
}

func (stubProfiles) GetAccessProfileRevision(context.Context, int, resource.ID, uint64) (*resource.AccessProfileRevision, error) {
	return nil, resource.ErrAccessProfileNotFound
}

type stubConnector struct{ hostaccess.HostConnector }

// TestPanicInADispatchIsIsolated covers AUDIT Q-04: a panic while one target
// is dispatched must not take the process down; the target fails as
// worker_panic, is never retried and its capacity is freed.
func TestPanicInADispatchIsIsolated(t *testing.T) {
	hostID, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	op, err := resource.NewOperation(1, resource.ActorRef{UserID: 1}, resource.OperationSpec{
		Targets: []resource.OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}},
		Task:    resource.TaskSpec{Name: "runtime.info", TimeoutSeconds: 10},
	}, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	store := &panickingStore{}
	woken := make(chan struct{}, 1)
	worker, err := New(Dependencies{
		Operations: store, Hosts: stubHosts{}, Profiles: stubProfiles{},
		Connector: stubConnector{}, ExecutionPolicy: func() domain.ExecutionPolicy { return domain.ExecutionPolicy{} },
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Wake: func(resource.OperationKey) { woken <- struct{}{} },
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	slot, ok := worker.Reserve(op)
	if !ok {
		t.Fatal("no capacity")
	}
	slot.Start(resource.Dispatch{Operation: op, Target: op.Spec.Targets[0], Attempt: 1})
	select {
	case <-woken: // must not panic the process
	case <-time.After(5 * time.Second):
		t.Fatal("the controller was not woken")
	}
	worker.running.Wait()
	store.mu.Lock()
	defer store.mu.Unlock()
	if store.state != resource.TargetFailed || store.result == nil || store.result.ErrorClass != "worker_panic" {
		t.Fatalf("target after panic = %s %+v", store.state, store.result)
	}
	if len(worker.classes[slots.Run].busy) != 0 {
		t.Fatalf("panicking dispatch left %d busy entries", len(worker.classes[slots.Run].busy))
	}
}
