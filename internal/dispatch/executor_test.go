package dispatch_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// failingInstaller records the Hosts it was asked for and fails.
type failingInstaller struct {
	mu    sync.Mutex
	hosts []resource.ID
}

func (f *failingInstaller) Ensure(_ context.Context, host *resource.Host, _ *resource.AccessProfileRevision, _ string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hosts = append(f.hosts, host.Metadata.ID)
	return true, errors.New("no executor")
}

type recheckLog struct {
	mu      sync.Mutex
	reasons []string
}

func (r *recheckLog) RequestHostRecheck(_ context.Context, _ int, _ resource.ID, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reasons = append(r.reasons, reason)
	return nil
}

// A detached run asks for the executor before it launches; until tasks run
// through it, a failed install does not fail the run.
func TestRunEnsuresTheExecutorBeforeItsTask(t *testing.T) {
	e := newDetachedEnv(t)
	installer, rechecks := &failingInstaller{}, &recheckLog{}
	e.installer, e.rechecker = installer, rechecks
	hosts := e.hosts(1)
	id := e.submit(hosts, 60, 1, "true")
	e.start(nil)
	op := e.waitTerminal(id, 30*time.Second)
	if op.Status.State != resource.OperationSucceeded {
		t.Fatalf("Operation %s, targets %v", op.Status.State, targetStates(op))
	}
	installer.mu.Lock()
	defer installer.mu.Unlock()
	rechecks.mu.Lock()
	defer rechecks.mu.Unlock()
	if len(installer.hosts) != 1 || installer.hosts[0] != hosts[0].Metadata.ID || len(rechecks.reasons) != 1 || rechecks.reasons[0] != "executor-changed" {
		t.Fatalf("installs %v, rechecks %v", installer.hosts, rechecks.reasons)
	}
}
