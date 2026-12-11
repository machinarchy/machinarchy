package dispatch_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess/executor"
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
	return true, executor.ErrChecksumMismatch
}

type recheckLog struct {
	mu      sync.Mutex
	reasons []string
}

func (r *recheckLog) RequestHostRecheck(_ context.Context, _ domain.WorkspaceID, _ resource.ID, reason string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reasons = append(r.reasons, reason)
	return nil
}

func (f *failingInstaller) Exec(context.Context, *resource.Host, *resource.AccessProfileRevision, string,
	agentv1.ExecRequest) (agentv1.ExecReply, error) {
	return agentv1.ExecReply{}, errors.New("a request was sent without the executor")
}

func (f *failingInstaller) ExecSecrets(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string,
	request agentv1.ExecRequest, _ []byte) (agentv1.ExecReply, error) {
	return f.Exec(ctx, host, profile, operationID, request)
}

// A run whose executor cannot be put on the Host fails the target and sends
// nothing (ADR-075 §2).
func TestFailedExecutorInstallFailsTheTarget(t *testing.T) {
	e := newDetachedEnv(t)
	installer, rechecks := &failingInstaller{}, &recheckLog{}
	e.installer, e.rechecker = installer, rechecks
	hosts := e.hosts(1)
	id := e.submit(hosts, 60, 1, "true")
	e.start(nil)
	op := e.waitTerminal(id, 30*time.Second)
	target := op.Status.Targets[0]
	if target.State != resource.TargetFailed || target.Result.ErrorClass != "executor_checksum_mismatch" {
		t.Fatalf("target = %s %+v", target.State, target.Result)
	}
	installer.mu.Lock()
	defer installer.mu.Unlock()
	rechecks.mu.Lock()
	defer rechecks.mu.Unlock()
	if len(installer.hosts) != 1 || installer.hosts[0] != hosts[0].Metadata.ID || len(rechecks.reasons) != 1 || rechecks.reasons[0] != "executor-changed" {
		t.Fatalf("installs %v, rechecks %v", installer.hosts, rechecks.reasons)
	}
}
