package bench

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"runtime"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/testutil/executortest"
	"github.com/machinarchy/machinarchy/internal/testutil/operationstest"
)

const (
	shortRuns = 2
	longRuns  = 10
	// A leak per Operation adds a goroutine per run (10 more runs here), a leak
	// per target adds 100; the count is steady at 13, so 5 is slack. Heap margins
	// are loose enough for allocator and GC noise.
	goroutineMargin = 5
	heapMarginMiB   = 16.0
	heapMarginRatio = 1.5
)

func startFleetWorker(tb testing.TB, f *fleet) {
	tb.Helper()
	policy := domain.ExecutionPolicy{Enabled: true, AllowAny: true}
	stack, err := operationstest.Start(dispatch.Dependencies{Operations: f.stores.Operations,
		Hosts: f.stores.ResourceHosts, Profiles: f.stores.ResourceProfiles, Connector: fakeConnector{}, Executor: executortest.Scripted{Program: fakeConnector{}},
		ExecutionPolicy: func() domain.ExecutionPolicy { return policy }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, 4)
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(stack.Stop)
}

// executeFleet runs a command on every Host, one Operation per shard, and
// waits for them.
func executeFleet(tb testing.TB, f *fleet) {
	tb.Helper()
	ctx := context.Background()
	var ops []*resource.Operation
	for shard := range (f.size + resource.MaxOperationTargets - 1) / resource.MaxOperationTargets {
		op, err := f.app.SubmitOperationForRule(ctx, f.owner, domain.TargetRule{Selector: fmt.Sprintf("shard=%d", shard)}, "",
			service.TaskRequest{Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 10})
		if err != nil {
			tb.Fatal(err)
		}
		ops = append(ops, op)
	}
	deadline := time.Now().Add(60 * time.Second)
	targets := 0
	for _, op := range ops {
		for {
			cur, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, op.ID)
			if err != nil {
				tb.Fatal(err)
			}
			if cur.IsTerminal() {
				if cur.Status.State != resource.OperationSucceeded {
					tb.Fatalf("operation ended %s", cur.Status.State)
				}
				targets += len(cur.Status.Targets)
				break
			}
			if time.Now().After(deadline) {
				tb.Fatal("operation did not finish in 60s")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	if targets != f.size {
		tb.Fatalf("operations covered %d of %d Hosts", targets, f.size)
	}
}

// settled returns goroutines and heap in use once background work has quieted.
func settled() (int, float64) {
	var m runtime.MemStats
	goroutines := runtime.NumGoroutine()
	for range 40 {
		time.Sleep(50 * time.Millisecond)
		runtime.GC()
		n := runtime.NumGoroutine()
		if n >= goroutines {
			break
		}
		goroutines = n
	}
	runtime.GC()
	runtime.ReadMemStats(&m)
	return goroutines, float64(m.HeapInuse) / (1 << 20)
}

// TestFleetNoGrowth fails when a long run of fleet Operations ends with more
// goroutines or heap than a short one: a leak per Operation or target grows
// with the number of runs.
func TestFleetNoGrowth(t *testing.T) {
	if testing.Short() {
		t.Skip("runs 12 fleet Operations")
	}
	f := newFleet(t)
	f.register(t, "web")
	startFleetWorker(t, f)

	for range shortRuns {
		executeFleet(t, f)
	}
	shortG, shortHeap := settled()
	for range longRuns {
		executeFleet(t, f)
	}
	longG, longHeap := settled()
	t.Logf("after %d runs: %d goroutines, %.1f MiB; after %d runs: %d goroutines, %.1f MiB",
		shortRuns, shortG, shortHeap, shortRuns+longRuns, longG, longHeap)

	if longG > shortG+goroutineMargin {
		t.Errorf("goroutines grew from %d to %d (margin %d)", shortG, longG, goroutineMargin)
	}
	if limit := shortHeap*heapMarginRatio + heapMarginMiB; longHeap > limit {
		t.Errorf("heap grew from %.1f MiB to %.1f MiB (limit %.1f)", shortHeap, longHeap, limit)
	}
}
