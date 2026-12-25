package bootstrap

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/controlmanager"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
)

// hungController enters a step that ignores its context until release is
// closed. With release nil it steps as normal.
type hungController struct{ entered, release chan struct{} }

func (hungController) Name() string                      { return "hung" }
func (hungController) Kind() controlmanager.ResourceKind { return "Hung" }
func (c hungController) Reconcile(context.Context, controlmanager.ResourceKey) (controlmanager.ReconcileResult, error) {
	close(c.entered)
	if c.release != nil {
		<-c.release
	}
	return controlmanager.ReconcileResult{}, nil
}

func (hungController) List(_ context.Context, after controlmanager.ResourceKey, _ int) ([]controlmanager.ResourceKey, error) {
	if after.ID != "" {
		return nil, nil
	}
	return []controlmanager.ResourceKey{{Kind: "Hung", WorkspaceID: 1, ID: "one"}}, nil
}

type closeRecorder struct{ closed bool }

func (c *closeRecorder) Close() error { c.closed = true; return nil }

// The engine gives up on a hanging worker before the shutdown budget ends. The
// process must still leave the database open, whatever else went wrong first
// (145.13). A worker that stops lets the runtime close as before.
func TestADatabaseIsNotClosedUnderAHungWorker(t *testing.T) {
	failure := errors.New("another component failed")
	for name, test := range map[string]struct {
		hang bool
		also workerLifecycle
	}{
		"hung":                         {hang: true},
		"hung after another's failure": {hang: true, also: funcWorker(func(ctx context.Context) error { <-ctx.Done(); return failure })},
		"stops":                        {},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			controller := hungController{entered: make(chan struct{})}
			if test.hang {
				controller.release = make(chan struct{})
			}
			recorder := &closeRecorder{}
			var opened *Runtime
			open := func(ctx context.Context, cfg bootconfig.Config) (*Runtime, error) {
				runtime, err := OpenControlManager(ctx, cfg)
				if err == nil {
					runtime.managerLock, opened = recorder, runtime
				}
				return runtime, err
			}
			cfg := bootconfig.Config{ListenAddr: "127.0.0.1:0", ShutdownTimeout: 10 * time.Second,
				Database: engineDatabase(t, bootconfig.SQLite), EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes"}
			done := make(chan error, 1)
			go func() {
				done <- runWithOpener(ctx, cfg, controlManagerServiceName, open, func(runtime *Runtime) (httpLifecycle, workerLifecycle, error) {
					engineConfig := controlmanager.DefaultConfig()
					engineConfig.ShutdownTimeout = 50 * time.Millisecond
					engine, err := controlmanager.NewEngine(controlmanager.Dependencies{Outbox: runtime.stores.Outbox}, engineConfig)
					if err != nil {
						return nil, nil, err
					}
					if err := engine.Register(controller); err != nil {
						return nil, nil, err
					}
					workers := combinedWorkers{engine}
					if test.also != nil {
						workers = append(workers, test.also)
					}
					return newFakeHTTP(), workers, nil
				})
			}()
			select {
			case <-controller.entered:
			case err := <-done:
				t.Fatalf("the process ended before the step: %v", err)
			}
			cancel()
			var err error
			select {
			case err = <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("the process did not stop")
			}
			if test.hang {
				close(controller.release)
				if recorder.closed {
					t.Error("the runtime was closed under a running worker")
				}
				if !errors.Is(err, errComponentsStillRunning) {
					t.Errorf("err = %v, want errComponentsStillRunning", err)
				}
				if closeErr := opened.Close(); closeErr != nil {
					t.Error(closeErr)
				}
				return
			}
			if err != nil || !recorder.closed {
				t.Fatalf("err = %v, closed = %v; want a clean stop", err, recorder.closed)
			}
		})
	}
}
