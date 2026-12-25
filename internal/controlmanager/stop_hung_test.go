package controlmanager

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// hungEngine has one worker, which enters a step that ignores its context
// until release is closed.
func hungEngine(t *testing.T) (engine *Engine, entered chan struct{}) {
	t.Helper()
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	engine = newTestEngine(t, &fakeHostKeys{keys: []resource.HostKey{{WorkspaceID: 1, ID: id}}}, &fakeOutbox{}, 1)
	engine.cfg.ShutdownTimeout = 20 * time.Millisecond
	entered = make(chan struct{})
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	replaceHostController(engine, controllerFunc{name: "hung", kind: HostResourceKind, run: func(context.Context, ResourceKey) (ReconcileResult, error) {
		close(entered)
		<-release
		return ReconcileResult{}, nil
	}})
	return engine, entered
}

func startResult(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("Start did not return")
		return nil
	}
}

// A worker that ignores the cancellation still uses the database, so Start
// must not report a clean stop (145.13).
func TestStartSaysThatAWorkerDidNotStop(t *testing.T) {
	engine, entered := hungEngine(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- engine.Start(ctx) }()
	<-entered
	cancel()
	if err := startResult(t, done); !errors.Is(err, ErrWorkersRunning) {
		t.Fatalf("Start() = %v, want ErrWorkersRunning", err)
	}
}

// The same after a failed startup scan, which used to wait for the worker
// without a limit.
func TestAFailedStartSaysThatAWorkerDidNotStop(t *testing.T) {
	engine, entered := hungEngine(t)
	failure := errors.New("scan failed")
	if err := engine.Register(controllerFunc{name: "broken", kind: widgetKind,
		run: func(context.Context, ResourceKey) (ReconcileResult, error) { return ReconcileResult{}, nil },
		list: func(context.Context, ResourceKey, int) ([]ResourceKey, error) {
			<-entered
			return nil, failure
		}}); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- engine.Start(context.Background()) }()
	if err := startResult(t, done); !errors.Is(err, ErrWorkersRunning) || !errors.Is(err, failure) {
		t.Fatalf("Start() = %v, want ErrWorkersRunning and the scan's failure", err)
	}
}
