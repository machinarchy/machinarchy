package ssh

import (
	"context"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ExecutorInstaller makes sure a Host holds the verified executor; the
// executor package implements it.
type ExecutorInstaller interface {
	Ensure(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (changed bool, err error)
}

// ensureExecutor runs before every task start (ADR-075 §2). Tasks do not run
// through the executor yet, so a failure is only logged and recorded on the
// Host; it does not fail the target.
func (a *Adapter) ensureExecutor(ctx context.Context, key resource.OperationKey, host *resource.Host, revision *resource.AccessProfileRevision) {
	if a.deps.Executor == nil {
		return
	}
	// A cancelled run stops the upload.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(ctx, key, cancel)
	changed, err := a.deps.Executor.Ensure(ctx, host, revision, string(key.ID))
	if err != nil {
		a.sink.Logger.Warn("executor is not ready on the host", "operation_id", key.ID, "host_id", host.Metadata.ID, "error", err)
	}
	if changed && a.deps.HostRechecker != nil {
		// The Host's Executor condition follows the record.
		if err := a.deps.HostRechecker.RequestHostRecheck(context.WithoutCancel(ctx), key.WorkspaceID, host.Metadata.ID, "executor-changed"); err != nil {
			a.sink.Logger.Warn("queue Host recheck after an executor change failed", "host_id", host.Metadata.ID, "error", err)
		}
	}
}
