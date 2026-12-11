// Package ssh dispatches targets over SSH: attached runs, detached launches
// and their poller, and fact collection (ADR-074 §4).
package ssh

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// ProfileReader reads the Access Profile revisions targets were pinned to.
type ProfileReader interface {
	GetAccessProfile(context.Context, domain.WorkspaceID, resource.ID) (*resource.AccessProfile, error)
	GetAccessProfileRevision(context.Context, domain.WorkspaceID, resource.ID, uint64) (*resource.AccessProfileRevision, error)
}

// HostConnector checks that a Host can be reached; the SSH connector of
// internal/hostaccess implements it.
type HostConnector interface {
	Verify(context.Context, *resource.Host, *resource.AccessProfileRevision) error
}

// Dependencies are what the adapter works with. Leases, HostRechecker and
// Poll are optional.
type Dependencies struct {
	Sink            *core.Sink
	Hosts           resource.HostRepository
	Profiles        ProfileReader
	Connector       HostConnector
	ExecutionPolicy func() domain.ExecutionPolicy
	Leases          resource.LeaseStore
	HostRechecker   HostRechecker
	Poll            PollConfig
	// Executor runs the tasks. Without one every task fails.
	Executor Executor
	// ItemSecrets resolves what Configuration items refer to. Without it a
	// task with secret references fails.
	ItemSecrets ItemSecrets
}

// Adapter runs committed SSH targets.
type Adapter struct {
	deps Dependencies
	sink *core.Sink
	mu   sync.Mutex
	// rechecked is when each Host was last queued for a recheck.
	rechecked map[resource.ID]time.Time
	// recheckPruned is when rechecked was last swept.
	recheckPruned time.Time
	// factsSlots bounds concurrent SSH fact collections.
	factsSlots chan struct{}
	// detached persists detached-execution progress.
	detached resource.DetachedTargetRepository
	// facts stores what hosts report about themselves.
	facts resource.HostFactsRepository
	// attempts records the attempts of retried runs.
	attempts resource.TargetAttemptRepository
}

// New builds an adapter over deps.
func New(deps Dependencies) (*Adapter, error) {
	if deps.Sink == nil || deps.Hosts == nil || deps.Profiles == nil || deps.Connector == nil || deps.ExecutionPolicy == nil {
		return nil, errors.New("SSH dispatcher requires a sink, persistence, a connector and a policy")
	}
	a := &Adapter{deps: deps, sink: deps.Sink, factsSlots: make(chan struct{}, sshFactsConcurrency)}
	store := deps.Sink.Operations
	a.detached, a.facts, a.attempts = store, store, store
	return a, nil
}

// Poll follows detached targets until ctx ends. It returns at once when the
// store or the dependencies cannot run them. After a restart it adopts what was
// launched and only polls.
func (a *Adapter) Poll(ctx context.Context) {
	if a.deps.Executor != nil && a.detached != nil {
		a.runPoller(ctx)
	}
}
