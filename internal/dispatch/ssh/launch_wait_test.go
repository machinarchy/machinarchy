package ssh

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"testing/synctest"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A detached launch that waits for the database sends nothing once its lease is
// lost or the worker stops, also when the database is back later.
func TestDetachedLaunchStopsWaitingWithItsLease(t *testing.T) {
	for name, tc := range map[string]struct {
		workerStops bool
		attempt     int
		reports     int
	}{
		"lease lost":                     {attempt: 1},
		"worker stops":                   {workerStops: true, attempt: 1, reports: 1},
		"worker stops during a relaunch": {workerStops: true, attempt: 2}, // the poller still has it
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				base, stopWorker := context.WithCancel(t.Context())
				defer stopWorker()
				lease, loseLease := context.WithCancel(base)
				defer loseLease()
				store, executor := &factsStore{}, &scriptedExecutor{}
				a := &Adapter{deps: Dependencies{Hosts: noHosts{}, Profiles: noProfiles{}, Executor: executor},
					sink: &core.Sink{Operations: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Metrics: core.NewMetrics(nil), Context: base}}
				op := &resource.Operation{ID: "operation-1", WorkspaceID: 1, Spec: resource.OperationSpec{Task: resource.ExecTask([]string{"uptime"}, true, 10)}}
				end := loseLease
				if tc.workerStops {
					end = stopWorker
				}
				time.AfterFunc(5*time.Second, end)
				began := time.Now()
				a.launchTarget(context.WithoutCancel(lease), lease, resource.OperationKey{WorkspaceID: 1, ID: op.ID}, op,
					resource.OperationTargetSpec{HostID: "host-1"}, tc.attempt)
				if took := time.Since(began); took != 5*time.Second {
					t.Fatalf("waited %s", took)
				}
				if len(executor.sent) != 0 || len(store.states) != tc.reports {
					t.Fatalf("sent %d requests, reported %v", len(executor.sent), store.states)
				}
				if tc.reports == 1 && (store.states[0] != resource.TargetInterrupted || store.results[0].ErrorClass != resource.ErrorClassWorkerStopped) {
					t.Fatalf("reported %v %+v", store.states, store.results[0])
				}
			})
		})
	}
}

// After the wait the target fails as before, and a request that went out is
// never repeated.
func TestAttachedRunGivesUpOnTheDatabase(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		executor := &scriptedExecutor{ensureErr: resource.NoAnswer(context.DeadlineExceeded)}
		began := time.Now()
		state, result, _ := attachedAttempt(t, executor)
		if state != resource.TargetFailed || result.ErrorClass != resource.ErrorClassConnectionFailed || len(executor.sent) != 0 {
			t.Fatalf("state = %q, result = %+v, sent %d", state, result, len(executor.sent))
		}
		if took := time.Since(began); took < 30*time.Second || took > 2*time.Minute {
			t.Fatalf("waited %s", took)
		}
	})
}
