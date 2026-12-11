package ssh

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// HostRechecker queues a reconcile of one Host.
type HostRechecker interface {
	RequestHostRecheck(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, reason string) error
}

// recheckInterval is the least time between two rechecks of the same Host:
// a bulk run against a changed host would otherwise write one event per
// target, and one pending reconcile is enough.
const recheckInterval = time.Minute

// recheckAfterHostKeyFailure asks for a reconcile of the Host when err is a
// host-key verification failure. It never fails the run.
func (a *Adapter) recheckAfterHostKeyFailure(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID, err error) {
	if a.deps.HostRechecker == nil || !errors.Is(err, resource.ErrSSHHostKey) {
		return
	}
	now := time.Now()
	a.mu.Lock()
	if last, ok := a.rechecked[hostID]; ok && now.Sub(last) < recheckInterval {
		a.mu.Unlock()
		return
	}
	if a.rechecked == nil {
		a.rechecked = map[resource.ID]time.Time{}
	}
	a.pruneRechecked(now)
	a.rechecked[hostID] = now
	a.mu.Unlock()
	if recheckErr := a.deps.HostRechecker.RequestHostRecheck(context.WithoutCancel(ctx), workspaceID, hostID, "host-key-rejected"); recheckErr != nil {
		a.sink.Logger.Warn("queue Host recheck after a host-key failure failed", "host_id", hostID, "error", recheckErr)
	}
}

// pruneRechecked drops entries that no longer throttle anything, so the map
// holds only recently failing Hosts. It sweeps at most once per interval.
// The caller holds a.mu.
func (a *Adapter) pruneRechecked(now time.Time) {
	if now.Sub(a.recheckPruned) < recheckInterval {
		return
	}
	a.recheckPruned = now
	for id, last := range a.rechecked {
		if now.Sub(last) >= recheckInterval {
			delete(a.rechecked, id)
		}
	}
}
