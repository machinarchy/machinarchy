// Package agent dispatches targets to host agents: it records their commands,
// settles the ones that are never delivered and stores the results (ADR-057,
// ADR-074 §4, ADR-082).
package agent

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Dependencies are what the adapter works with. Transport and Bindings are
// nil in a process without the agent gateway.
type Dependencies struct {
	Sink      *core.Sink
	Transport Transport
	Bindings  Bindings
	// Secrets guards the secrets of configuration tasks; without it such a
	// task is not sent and no output of one is kept.
	Secrets *CommandSecrets
	// ResultGrace is added to a command's lifetime and timeout before a
	// target without a result becomes Lost (default 2 minutes).
	ResultGrace time.Duration
	// HostRechecker, when set, is asked to reconcile a Host whose
	// RootExecutor record changed.
	HostRechecker interface {
		RequestHostRecheck(ctx context.Context, workspaceID int, id resource.ID, reason string) error
	}
}

// Adapter runs committed agent targets.
type Adapter struct {
	deps Dependencies
	sink *core.Sink
	// capabilities stores agent commands; nil when Operations does not
	// implement it.
	capabilities resource.CapabilityRepository
	// facts stores what hosts report about themselves; nil when Operations
	// does not implement it.
	facts resource.HostFactsRepository
	// catalogs stores the answers to catalog commands; nil when Operations
	// does not implement it.
	catalogs resource.ConfigCatalogRepository
}

// New builds an adapter over deps.
func New(deps Dependencies) (*Adapter, error) {
	if deps.Sink == nil {
		return nil, errors.New("agent dispatcher requires a sink")
	}
	if deps.ResultGrace <= 0 {
		deps.ResultGrace = defaultCapabilityResultGrace
	}
	a := &Adapter{deps: deps, sink: deps.Sink}
	a.capabilities, _ = deps.Sink.Operations.(resource.CapabilityRepository)
	a.facts, _ = deps.Sink.Operations.(resource.HostFactsRepository)
	a.catalogs, _ = deps.Sink.Operations.(resource.ConfigCatalogRepository)
	return a, nil
}
