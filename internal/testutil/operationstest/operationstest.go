// Package operationstest runs the Operation controller and its dispatcher
// together, as the Control Manager does.
package operationstest

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
)

// noOutbox claims nothing, so a test engine never takes events another
// engine in the same test waits for; wakes and the resync find the work.
type noOutbox struct{ eventing.OutboxStore }

func (noOutbox) Claim(context.Context, string, string, time.Time, time.Duration, int) ([]eventing.ClaimedEvent, error) {
	return nil, nil
}
func (noOutbox) Prune(context.Context, time.Time, int) (int64, error) { return 0, nil }

// Stack is one process's Operation execution.
type Stack struct {
	Worker *dispatch.Dispatcher
	// Stop cancels both and waits for them. It is idempotent.
	Stop func()
}

// Start runs a worker and a controller over deps. Engine leases are
// deps.Leases (nil for one process).
func Start(deps dispatch.Dependencies, workers int) (*Stack, error) {
	operations, ok := deps.Operations.(interface {
		resource.OperationStore
		resource.DispatchRepository
		resource.OperationApprovalRepository
	})
	if !ok {
		return nil, errors.New("operation store does not support dispatch")
	}
	engine, err := controlmanager.NewEngine(controlmanager.Dependencies{Outbox: noOutbox{}, Leases: deps.Leases, Logger: deps.Logger}, controlmanager.DefaultConfig())
	if err != nil {
		return nil, err
	}
	var controller *controlmanager.OperationController
	deps.Wake = func(key resource.OperationKey) {
		engine.Wake(controlmanager.ResourceKey{Kind: controlmanager.OperationResourceKind, WorkspaceID: key.WorkspaceID, ID: string(key.ID)})
	}
	deps.Settle = func(ctx context.Context, key resource.OperationKey) { controller.Settle(ctx, key) }
	worker, err := dispatch.New(deps, workers)
	if err != nil {
		return nil, err
	}
	controller, err = controlmanager.NewOperationController(controlmanager.OperationControllerDependencies{Operations: operations,
		Dispatcher: worker, ExecutionPolicy: deps.ExecutionPolicy, Logger: deps.Logger, LeaseTTL: deps.LeaseTTL})
	if err != nil {
		return nil, err
	}
	if err := engine.Register(controller, controller.Settings()); err != nil {
		return nil, err
	}
	// No deadline: the engine and worker run until the caller stops them.
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(2)
	var failed error
	var mu sync.Mutex
	run := func(start func(context.Context) error) {
		defer wg.Done()
		if err := start(ctx); err != nil && !errors.Is(err, context.Canceled) {
			mu.Lock()
			failed = errors.Join(failed, err)
			mu.Unlock()
		}
	}
	go run(engine.Start)
	go run(worker.Start)
	var once sync.Once
	return &Stack{Worker: worker, Stop: func() {
		once.Do(func() {
			cancel()
			wg.Wait()
			if failed != nil {
				panic(failed)
			}
		})
	}}, nil
}
