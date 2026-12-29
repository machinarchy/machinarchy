package controlmanager

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// AgentLeaseInterval is how often agents that are gone are looked for: a Host
// is called so within twenty seconds after the lease of its agent ended.
const AgentLeaseInterval = 15 * time.Second

// agentLeaseOverlap is how far a look goes back into the one before: the
// servers that write leases do not agree on the time to the second.
const agentLeaseOverlap = 5 * time.Second

// EndedAgentLeases finds the Hosts whose agent's lease ended after one time
// and at or before another.
type EndedAgentLeases interface {
	HostsWithEndedAgentLease(ctx context.Context, after, until time.Time) ([]resource.HostKey, error)
}

// AgentLeaseWatch asks for a check of each Host whose agent is gone, without
// waiting for the Host's turn (roadmap 161.6).
type AgentLeaseWatch struct {
	source   EndedAgentLeases
	interval time.Duration
	// from is when the first look may be made: an agent has one lease to come
	// back after this server started.
	from time.Time
	// seen is how far the last look went; zero before the first one.
	seen time.Time
}

// NewAgentLeaseWatch looks every interval, from `from` on.
func NewAgentLeaseWatch(source EndedAgentLeases, interval time.Duration, from time.Time) *AgentLeaseWatch {
	return &AgentLeaseWatch{source: source, interval: interval, from: from}
}

// Look asks check for each Host whose agent's lease ended since the last look,
// and on the first look for every one. Of several servers one does it: leases
// is nil where there is only one.
func (w *AgentLeaseWatch) Look(ctx context.Context, now time.Time, leases resource.LeaseStore, owner string, check func(ResourceKey)) error {
	if now.Before(w.from) {
		return nil
	}
	if leases != nil {
		_, held, err := leases.AcquireResourceLease(ctx, resource.Lease{Kind: "resync", WorkspaceID: domain.DefaultWorkspaceID, ID: "agent-lease", Owner: owner},
			now, resyncLeaseTTL(w.interval))
		if err != nil {
			return err
		}
		if !held {
			// Taking over later, this server looks at everything again.
			w.seen = time.Time{}
			return nil
		}
	}
	after := w.seen
	if !after.IsZero() {
		after = after.Add(-agentLeaseOverlap)
	}
	hosts, err := w.source.HostsWithEndedAgentLease(ctx, after, now)
	if err != nil {
		return err
	}
	for _, host := range hosts {
		check(ResourceKey{Kind: HostResourceKind, WorkspaceID: host.WorkspaceID, ID: string(host.ID)})
	}
	w.seen = now
	return nil
}

// WatchAgentLeases has the engine look for agents that are gone. Call it
// before Start.
func (e *Engine) WatchAgentLeases(watch *AgentLeaseWatch) { e.agentWatch = watch }

func (e *Engine) agentLeaseLoop(ctx context.Context) {
	ticker := time.NewTicker(e.agentWatch.interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		err := e.panics.resync.Catch(ctx, func(ctx context.Context) error {
			return e.agentWatch.Look(ctx, e.now(), e.deps.Leases, e.ownerID, func(key ResourceKey) { e.enqueue(key) })
		})
		if err != nil && !errors.Is(err, context.Canceled) {
			e.deps.Logger.Warn("could not look for agents that are gone", "error_class", errorClass(err), "error", err)
		}
	}
}
