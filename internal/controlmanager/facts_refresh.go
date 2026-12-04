package controlmanager

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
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
// Operation worker runs them and stores the results; the controller only
// submits.
// It reads from hosts and changes nothing on them, so it needs neither the
// execution policy nor the confirmation of a protected environment.

const (
	// factsCadence is the time between two steps of a workspace.
	factsCadence     = time.Minute
	factsStepTimeout = time.Minute
	factsPageSize    = 200
	// factsKeyID names the one key a workspace has.
	factsKeyID = "hosts"
)

// FactsRefresherDependencies are the stores a FactsRefresher works on.
type FactsRefresherDependencies struct {
	Due   resource.FactsRefreshRepository
	Hosts interface {
		ListHostKeys(context.Context, resource.HostKeyCursor) ([]resource.HostKey, error)
		GetHost(context.Context, int, resource.ID) (*resource.Host, error)
	}
	Profiles interface {
		GetAccessProfile(context.Context, int, resource.ID) (*resource.AccessProfile, error)
		GetAccessProfileRevision(context.Context, int, resource.ID, uint64) (*resource.AccessProfileRevision, error)
	}
	Operations interface {
		CreateOperation(context.Context, *resource.Operation) error
	}
	// Agents refreshes agent Hosts (needs the agent gateway); SSH refreshes
	// SSH Hosts, which the Operation worker then logs in to.
	Agents, SSH bool
	// Packages makes this the package inventory refresh (ADR-070): it submits
	// system.packages, and Due lists the Hosts due for that.
	Packages   bool
	Registerer prometheus.Registerer
	Logger     *slog.Logger
}

// FactsRefresher is the controller that keeps the facts of Hosts no older than
// its interval. It has one key per workspace with Hosts.
type FactsRefresher struct {
	deps     FactsRefresherDependencies
	interval time.Duration
	now      func() time.Time
	// capability is what is submitted; kind names the refresh in its
	// controller, audit source, metrics and logs.
	capability, kind string

	operations, targets, failures prometheus.Counter
}

// NewFactsRefresher builds a FactsRefresher. interval must be positive;
// Registerer and Logger may be nil.
func NewFactsRefresher(deps FactsRefresherDependencies, interval time.Duration) (*FactsRefresher, error) {
	if deps.Due == nil || deps.Hosts == nil || deps.Profiles == nil || deps.Operations == nil || interval <= 0 || !deps.Agents && !deps.SSH ||
		// Only agents report an inventory.
		deps.Packages && deps.SSH {
		return nil, errors.New("fact refresh needs its stores, a positive interval and a kind of Host to refresh")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	r := &FactsRefresher{deps: deps, interval: interval, now: time.Now,
		capability: agentv1.CapabilitySystemFacts, kind: "facts"}
	if deps.Packages {
		r.capability, r.kind = agentv1.CapabilitySystemPackages, "packages"
	}
	counter := func(name, help string) prometheus.Counter {
		return prometheus.NewCounter(prometheus.CounterOpts{Namespace: "machinarchy", Name: r.kind + "_refresh_" + name, Help: help})
	}
	r.operations = counter("operations_total", r.capability+" Operations created by the "+r.kind+" refresh.")
	r.targets = counter("targets_total", "Hosts asked by the "+r.kind+" refresh.")
	r.failures = counter("failures_total", "Steps of the "+r.kind+" refresh that failed.")
	telemetry.MustRegister(deps.Registerer, r.operations, r.targets, r.failures)
	return r, nil
}

func (r *FactsRefresher) Name() string       { return r.kind + "-refresh" }
func (r *FactsRefresher) Kind() ResourceKind { return ResourceKind(r.Name()) }

// Settings are the refresh's own engine settings. A failed step is tried again
// after the cadence.
func (r *FactsRefresher) Settings() ControllerConfig {
	return ControllerConfig{Workers: 1, StepTimeout: factsStepTimeout, ResyncInterval: factsCadence,
		RetryBaseDelay: factsCadence, RetryMaxDelay: factsCadence}
}

// List returns one key per workspace that has Hosts, by seeking the first Host
// of each following workspace.
func (r *FactsRefresher) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	var keys []ResourceKey
	next := after.WorkspaceID + 1
	for len(keys) < limit {
		hosts, err := r.deps.Hosts.ListHostKeys(ctx, resource.HostKeyCursor{AfterWorkspaceID: next, Limit: 1})
		if err != nil {
			return nil, err
		}
		if len(hosts) == 0 {
			break
		}
		keys = append(keys, ResourceKey{Kind: r.Kind(), WorkspaceID: hosts[0].WorkspaceID, ID: factsKeyID})
		next = hosts[0].WorkspaceID + 1
	}
	return keys, nil
}

// Reconcile creates at most one Operation for the workspace, of at most
// resource.MaxOperationTargets Hosts; the rest wait for the next step.
func (r *FactsRefresher) Reconcile(ctx context.Context, key ResourceKey) (result ReconcileResult, retErr error) {
	completed := false
	defer func() {
		// A panic is a failure too; the engine recovers it.
		if !completed || retErr != nil && !errors.Is(retErr, context.Canceled) {
			r.failures.Inc()
		}
	}()
	retErr = r.refresh(ctx, key.WorkspaceID)
	completed = true
	if retErr != nil {
		return ReconcileResult{}, retErr
	}
	return ReconcileResult{RequeueAfter: factsCadence}, nil
}

func (r *FactsRefresher) refresh(ctx context.Context, workspaceID int) error {
	cutoff := r.now().Add(-r.interval)
	after := resource.HostKey{WorkspaceID: workspaceID}
	var targets []resource.OperationTargetSpec
	for more := true; more; {
		due, err := r.deps.Due.ListHostsDueForFacts(ctx, cutoff, r.deps.SSH, after, factsPageSize)
		if err != nil {
			return err
		}
		more = len(due) == factsPageSize
		for _, host := range due {
			if host.WorkspaceID != workspaceID || len(targets) == resource.MaxOperationTargets {
				more = false
				break
			}
			after = host.HostKey
			target, ok, err := r.target(ctx, host)
			if err != nil {
				return err
			}
			if ok {
				targets = append(targets, target)
			}
		}
	}
	if len(targets) == 0 {
		return nil
	}
	return r.submit(ctx, workspaceID, targets)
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
		// batch; the retried step snapshots again.
		return fmt.Errorf("create the %s refresh of workspace %d: %w", r.kind, workspaceID, err)
	}
	r.operations.Inc()
	r.targets.Add(float64(len(targets)))
	r.deps.Logger.Info(r.kind+" refresh submitted", "operation_id", op.ID, "workspace_id", workspaceID, "hosts", len(targets))
	return nil
}
