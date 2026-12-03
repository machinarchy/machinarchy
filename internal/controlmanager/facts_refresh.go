package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/telemetry"
)

// Fact refresh: the Control Manager asks agent Hosts, and with the SSH opt-in
// SSH Hosts, for their facts again by creating ordinary system.facts
// capability Operations with no creator. The package inventory refresh does
// the same with system.packages for agent Hosts. The
// Operation worker runs them and stores the results; this sweep only submits.
// It reads from hosts and changes nothing on them, so it needs neither the
// execution policy nor the confirmation of a protected environment.

const (
	factsSweepEvery = time.Minute
	// factsSweepTimeout stays below factsLeaseTTL, so a sweep ends while its
	// lease still keeps other replicas out.
	factsSweepTimeout = time.Minute
	factsLeaseTTL     = 2 * time.Minute
	factsPageSize     = 200
)

// FactsRefresherDependencies are the stores a FactsRefresher works on.
type FactsRefresherDependencies struct {
	Due   resource.FactsRefreshRepository
	Hosts interface {
		GetHost(context.Context, int, resource.ID) (*resource.Host, error)
	}
	Profiles interface {
		GetAccessProfile(context.Context, int, resource.ID) (*resource.AccessProfile, error)
		GetAccessProfileRevision(context.Context, int, resource.ID, uint64) (*resource.AccessProfileRevision, error)
	}
	Operations interface {
		CreateOperation(context.Context, *resource.Operation) error
	}
	// Leases lets one replica sweep at a time; nil where only one Control
	// Manager can run (SQLite).
	Leases resource.LeaseStore
	// Agents refreshes agent Hosts (needs the agent gateway); SSH refreshes
	// SSH Hosts, which the Operation worker then logs in to.
	Agents, SSH bool
	// Packages makes this the package inventory refresh (ADR-070): it submits
	// system.packages, and Due lists the Hosts due for that.
	Packages   bool
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// FactsRefresher keeps the facts of Hosts no older than its interval.
type FactsRefresher struct {
	deps     FactsRefresherDependencies
	interval time.Duration
	owner    string
	now      func() time.Time
	every    time.Duration
	// capability is what is submitted; kind names the refresh in its lease,
	// audit source, metrics and logs.
	capability, kind string

	operations, targets, failures prometheus.Counter
}

// NewFactsRefresher builds a FactsRefresher. interval must be positive;
// Leases, Registerer and Logger may be nil.
func NewFactsRefresher(deps FactsRefresherDependencies, interval time.Duration) (*FactsRefresher, error) {
	if deps.Due == nil || deps.Hosts == nil || deps.Profiles == nil || deps.Operations == nil || interval <= 0 || !deps.Agents && !deps.SSH ||
		// Only agents report an inventory.
		deps.Packages && deps.SSH {
		return nil, errors.New("fact refresh needs its stores, a positive interval and a kind of Host to refresh")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	owner, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate fact refresh owner: %w", err)
	}
	r := &FactsRefresher{deps: deps, interval: interval, owner: string(owner), now: time.Now, every: factsSweepEvery,
		capability: agentv1.CapabilitySystemFacts, kind: "facts"}
	if deps.Packages {
		r.capability, r.kind = agentv1.CapabilitySystemPackages, "packages"
	}
	counter := func(name, help string) prometheus.Counter {
		return prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: r.kind + "_refresh_" + name, Help: help})
	}
	r.operations = counter("operations_total", r.capability+" Operations created by the "+r.kind+" refresh.")
	r.targets = counter("targets_total", "Hosts asked by the "+r.kind+" refresh.")
	r.failures = counter("failures_total", "Sweeps of the "+r.kind+" refresh that failed.")
	telemetry.MustRegister(deps.Registerer, r.operations, r.targets, r.failures)
	return r, nil
}

// Start sweeps until ctx ends. A failed sweep is logged and retried next tick.
func (r *FactsRefresher) Start(ctx context.Context) error {
	timer := time.NewTimer(0)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}
		r.sweep(ctx)
		timer.Reset(r.every)
	}
}

func (r *FactsRefresher) sweep(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.failures.Inc()
			r.deps.Logger.Error(r.kind+" refresh panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	if err := r.Once(ctx); err != nil && ctx.Err() == nil {
		r.failures.Inc()
		r.deps.Logger.Error(r.kind+" refresh failed", "error", err)
	}
}

// Once creates at most one Operation per workspace, of at most
// resource.MaxOperationTargets Hosts; the rest wait for the next sweep.
func (r *FactsRefresher) Once(ctx context.Context) (retErr error) {
	ctx, cancel := context.WithTimeout(ctx, factsSweepTimeout)
	defer cancel()
	if r.deps.Leases != nil {
		lease, acquired, err := r.deps.Leases.AcquireResourceLease(ctx, resource.Lease{
			Kind: r.kind + "-refresh", WorkspaceID: domain.DefaultWorkspaceID, ID: "agent-hosts", Owner: r.owner,
		}, r.now(), factsLeaseTTL)
		if err != nil {
			return fmt.Errorf("acquire %s refresh lease: %w", r.kind, err)
		}
		if !acquired {
			return nil
		}
		defer func() {
			releaseCtx, release := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
			defer release()
			if err := r.deps.Leases.ReleaseResourceLease(releaseCtx, lease); err != nil {
				retErr = errors.Join(retErr, fmt.Errorf("release %s refresh lease: %w", r.kind, err))
			}
		}()
	}

	cutoff := r.now().Add(-r.interval)
	var after resource.HostKey
	var targets []resource.OperationTargetSpec
	var workspaceID int
	var failed []error
	submit := func() {
		if len(targets) == 0 {
			return
		}
		// One workspace's failure does not stop the others.
		if err := r.submit(ctx, workspaceID, targets); err != nil {
			failed = append(failed, err)
		}
		targets = nil
	}
	for {
		due, err := r.deps.Due.ListHostsDueForFacts(ctx, cutoff, r.deps.SSH, after, factsPageSize)
		if err != nil {
			return errors.Join(append(failed, err)...)
		}
		for _, host := range due {
			key := host.HostKey
			if key.WorkspaceID != workspaceID {
				submit()
				workspaceID = key.WorkspaceID
			}
			if len(targets) == resource.MaxOperationTargets {
				continue
			}
			target, ok, err := r.target(ctx, host)
			if err != nil {
				return errors.Join(append(failed, err)...)
			}
			if ok {
				targets = append(targets, target)
			}
		}
		if len(due) < factsPageSize {
			break
		}
		after = due[len(due)-1].HostKey
	}
	submit()
	return errors.Join(failed...)
}

// target snapshots a due Host. ok is false for one that cannot run a
// refresh now: gone, or its Access Profile is deleted or disabled, or its
// connector is not one this refresher covers.
func (r *FactsRefresher) target(ctx context.Context, due resource.FactsDueHost) (resource.OperationTargetSpec, bool, error) {
	key := due.HostKey
	var none resource.OperationTargetSpec
	host, err := r.deps.Hosts.GetHost(ctx, key.WorkspaceID, key.ID)
	if errors.Is(err, resource.ErrHostNotFound) {
		return none, false, nil
	}
	if err != nil {
		return none, false, fmt.Errorf("read Host %s: %w", key.ID, err)
	}
	if host.Spec.Presence != resource.PresenceManaged || host.Spec.AccessProfileID == "" {
		return none, false, nil
	}
	profile, err := r.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, host.Spec.AccessProfileID)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return none, false, nil
	}
	if err != nil {
		return none, false, fmt.Errorf("read the Access Profile of Host %s: %w", key.ID, err)
	}
	if profile.DeletedAt != nil {
		return none, false, nil
	}
	revision, err := r.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, profile.ID, profile.CurrentRevision)
	if err != nil {
		return none, false, fmt.Errorf("read the Access Profile revision of Host %s: %w", key.ID, err)
	}
	// An agent Host without an agent could only fail.
	agent := r.deps.Agents && due.AgentBound && revision.Spec.Connector == resource.ConnectorAgent
	ssh := r.deps.SSH && revision.Spec.Connector == resource.ConnectorSSH
	if !revision.Spec.Enabled || !agent && !ssh {
		return none, false, nil
	}
	return resource.OperationTargetSpec{HostID: host.Metadata.ID, HostGeneration: host.Metadata.Generation, DisplayName: host.Metadata.Name,
		AccessProfileID: profile.ID, AccessProfileRevision: profile.CurrentRevision}, true, nil
}

// submit creates the Operation. Its audit event has no actor and names the
// fact refresh as its source.
func (r *FactsRefresher) submit(ctx context.Context, workspaceID int, targets []resource.OperationTargetSpec) error {
	op, err := resource.NewCapabilityOperation(workspaceID, resource.ActorRef{}, resource.OperationSpec{Targets: targets,
		Capability: &resource.CapabilitySpec{Name: r.capability, TimeoutSeconds: resource.DefaultCapabilityTimeoutSecs}}, r.now())
	if err != nil {
		return fmt.Errorf("build the %s refresh of workspace %d: %w", r.kind, workspaceID, err)
	}
	if err := r.deps.Operations.CreateOperation(domain.WithAuditActor(ctx, domain.AuditActor{Source: r.kind + "-refresh"}), op); err != nil {
		// A Host or profile that changed since its snapshot rejects the whole
		// batch; the next sweep snapshots again.
		return fmt.Errorf("create the %s refresh of workspace %d: %w", r.kind, workspaceID, err)
	}
	r.operations.Inc()
	r.targets.Add(float64(len(targets)))
	r.deps.Logger.Info(r.kind+" refresh submitted", "operation_id", op.ID, "workspace_id", workspaceID, "hosts", len(targets))
	return nil
}
