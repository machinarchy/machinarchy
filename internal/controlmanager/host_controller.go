package controlmanager

import (
	"context"
	"errors"
	"hash/fnv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/platform/telemetry"
)

const (
	// DefaultProbeStaleness is how long a Host may go without a probe result
	// before it counts as overdue: twice the default resync.
	DefaultProbeStaleness = 10 * time.Minute
	// probeRefusedRetry is when a refused probe is asked for again.
	probeRefusedRetry = 5 * time.Second
	probeWriteTries   = 3
	// sshCheckJitterDivisor spreads the checks of ready SSH Hosts over the
	// last tenth of an interval added to it.
	sshCheckJitterDivisor = 10
)

// HostController reconciles Hosts. It does no remote I/O: checks are probes
// whose results come back through ProbeFinished (ADR-074 §4).
type HostController struct {
	hosts          resource.HostRepository
	prober         resource.Prober
	connectorRetry time.Duration
	staleness      time.Duration
	wake           func(ResourceKey)
	now            func() time.Time
	mu             sync.Mutex
	// probed holds the generation of a result whose wake is still to be
	// handled: that step must not ask for the same check again.
	probed map[ResourceKey]uint64
	// requested holds the Hosts an event asked to check ahead of their
	// interval. false: the prober has not accepted the check yet.
	requested map[ResourceKey]bool
	// sshInterval is how long a ready SSH Host goes between checks; 0 checks
	// it at every step.
	sshInterval   time.Duration
	hostKeyEvents *prometheus.CounterVec
	operations    resource.OperationRepository
	operationRefs resource.OperationHostReferenceRepository
}

// NewHostController builds a controller with the default resync and no
// Operation coordination; production uses NewHostControllerWithOperations.
func NewHostController(hosts resource.HostRepository, prober resource.Prober) (*HostController, error) {
	return NewHostControllerWithResync(hosts, prober, 5*time.Minute)
}

func NewHostControllerWithResync(hosts resource.HostRepository, prober resource.Prober, resync time.Duration) (*HostController, error) {
	return NewHostControllerWithOperations(hosts, prober, resync, nil)
}

// hostKeyEventReasons maps the Ready reasons that need attention to the
// event label of machinarchy_controlmanager_host_key_events_total.
var hostKeyEventReasons = map[string]string{
	"HostKeyPendingApproval": "pending_approval",
	"HostKeyChanged":         "changed",
	"HostKeyTrusting":        "tofu_pinned",
}

// RegisterMetrics exports host-key events: one count per Host entering
// HostKeyPendingApproval or HostKeyChanged, and per TOFU pin.
func (c *HostController) RegisterMetrics(registerer prometheus.Registerer) {
	c.hostKeyEvents = prometheus.NewCounterVec(prometheus.CounterOpts{Namespace: "machinarchy", Subsystem: "controlmanager",
		Name: "host_key_events_total", Help: "Hosts entering a host-key state: pending_approval, changed (an untrusted key), tofu_pinned."}, []string{"event"})
	telemetry.MustRegister(registerer, c.hostKeyEvents)
}

func (c *HostController) countHostKeyEvent(previous []resource.Condition, reason string) {
	event, ok := hostKeyEventReasons[reason]
	if !ok || c.hostKeyEvents == nil || resource.ReadyReason(previous) == reason {
		return
	}
	c.hostKeyEvents.WithLabelValues(event).Inc()
}

func NewHostControllerWithOperations(hosts resource.HostRepository, prober resource.Prober, resync time.Duration, operations resource.OperationRepository) (*HostController, error) {
	if hosts == nil {
		return nil, errors.New("host controller requires a host repository")
	}
	if resync <= 0 {
		resync = 5 * time.Minute
	}
	controller := &HostController{hosts: hosts, prober: prober, connectorRetry: resync, operations: operations,
		staleness: DefaultProbeStaleness, now: time.Now, probed: map[ResourceKey]uint64{},
		requested: map[ResourceKey]bool{}}
	if lister, ok := operations.(resource.OperationHostReferenceRepository); ok {
		controller.operationRefs = lister
	}
	return controller, nil
}

// SetWake sets how a stored probe result queues its Host again. Call it
// before the engine and the prober start.
func (c *HostController) SetWake(wake func(ResourceKey)) { c.wake = wake }

// SetProbeStaleness sets how long a Host may go without a probe result.
func (c *HostController) SetProbeStaleness(bound time.Duration) {
	if bound > 0 {
		c.staleness = bound
	}
}

// SetSSHCheckInterval sets how long a ready SSH Host goes between checks.
// Call it before the engine starts.
func (c *HostController) SetSSHCheckInterval(interval time.Duration) { c.sshInterval = interval }

// Requested records that an event, not the resync, queued the Host: a run's
// connection failure or a changed Access Profile must not wait for the interval.
// It is held in memory, so a crash before the check leaves the Host to its
// interval.
func (c *HostController) Requested(key ResourceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requested[key] = false
}

func (c *HostController) forget(key ResourceKey) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.requested, key)
	delete(c.probed, key)
}

// nextCheck is when a ready SSH Host with a result for its generation is due.
// Other Hosts are not on the interval. Each Host adds a fixed share of up to a
// tenth of the interval, so Hosts last checked together spread out.
func (c *HostController) nextCheck(host *resource.Host) (time.Time, bool) {
	ready, _ := resource.ReadyCondition(host.Status.Conditions)
	if c.sshInterval <= 0 || host.Status.ObservedGeneration != host.Metadata.Generation || host.Status.LastObservedAt == nil ||
		ready.Status != resource.ConditionTrue || ready.Reason != resource.ReasonSSHVerified {
		return time.Time{}, false
	}
	var jitter time.Duration
	if spread := c.sshInterval / sshCheckJitterDivisor; spread > 0 {
		hash := fnv.New32a()
		_, _ = hash.Write([]byte(host.Metadata.ID)) // never fails
		jitter = spread / 1000 * time.Duration(hash.Sum32()%1000)
	}
	return host.Status.LastObservedAt.Add(c.sshInterval + jitter), true
}

func (c *HostController) Name() string       { return "host" }
func (c *HostController) Kind() ResourceKind { return HostResourceKind }

// List pages through every Host of every workspace for the resync.
func (c *HostController) List(ctx context.Context, after ResourceKey, limit int) ([]ResourceKey, error) {
	hosts, err := c.hosts.ListHostKeys(ctx, resource.HostKeyCursor{AfterWorkspaceID: after.WorkspaceID, AfterID: after.ID, Limit: limit})
	if err != nil {
		return nil, err
	}
	keys := make([]ResourceKey, 0, len(hosts))
	for _, host := range hosts {
		keys = append(keys, ResourceKey{Kind: HostResourceKind, WorkspaceID: host.WorkspaceID, ID: string(host.ID)})
	}
	return keys, nil
}

//nolint:gocognit // predates the limit; split when next reworked
func (c *HostController) Reconcile(ctx context.Context, key ResourceKey) (ReconcileResult, error) {
	id, err := resource.ParseResourceID(key.ID)
	if err != nil {
		return ReconcileResult{}, Permanent(err)
	}
	host, err := c.hosts.GetHost(ctx, key.WorkspaceID, id)
	if errors.Is(err, resource.ErrHostNotFound) {
		c.forget(key)
		return ReconcileResult{}, nil
	}
	if err != nil {
		return ReconcileResult{}, err
	}
	if host.Spec.Presence == resource.PresenceAbsent {
		c.forget(key)
		if c.operationRefs != nil && c.operations != nil {
			keys, listErr := c.operationRefs.ListActiveOperationsForHost(ctx, key.WorkspaceID, id)
			if listErr != nil {
				return ReconcileResult{}, listErr
			}
			for _, operationKey := range keys {
				operation, getErr := c.operations.GetOperation(ctx, operationKey.WorkspaceID, operationKey.ID)
				if errors.Is(getErr, resource.ErrOperationNotFound) {
					continue
				}
				if getErr != nil {
					return ReconcileResult{}, getErr
				}
				if operation.IsTerminal() || operation.Status.CancelAsked {
					continue
				}
				expected := operation.Revision
				if err := operation.RequestCancel(time.Now()); err != nil {
					return ReconcileResult{}, err
				}
				if err := c.operations.UpdateOperation(ctx, operation, expected); err != nil && !errors.Is(err, resource.ErrConflict) {
					return ReconcileResult{}, err
				}
			}
			if len(keys) > 0 {
				return ReconcileResult{RequeueAfter: time.Second}, nil
			}
		}
		return ReconcileResult{}, c.hosts.DeleteHost(ctx, key.WorkspaceID, id, host.Metadata.Revision)
	}
	if c.prober == nil {
		c.forget(key)
		conditions := []resource.Condition{
			{Type: "Ready", Status: resource.ConditionFalse, Reason: "ConnectorUnavailable", Message: "No Host convergence adapter is configured"},
			{Type: "Reachable", Status: resource.ConditionUnknown, Reason: "ConnectorUnavailable"},
			{Type: "Configured", Status: resource.ConditionUnknown, Reason: "ConnectorUnavailable"},
		}
		if host.Status.ObservedGeneration == host.Metadata.Generation && sameConditions(host.Status.Conditions, conditions) {
			return ReconcileResult{RequeueAfter: c.connectorRetry}, nil
		}
		if err := c.hosts.ObserveHost(ctx, resource.ObserveHostCommand{
			WorkspaceID:        key.WorkspaceID,
			ID:                 id,
			ExpectedGeneration: host.Metadata.Generation,
			Phase:              host.Status.Phase,
			Conditions:         conditions,
			Now:                time.Now(),
		}); err != nil {
			return ReconcileResult{}, err
		}
		return ReconcileResult{RequeueAfter: c.connectorRetry}, nil
	}
	return c.probe(ctx, key, host)
}

// probe asks for a check of the Host and ages out a result that never came.
func (c *HostController) probe(ctx context.Context, key ResourceKey, host *resource.Host) (ReconcileResult, error) {
	generation := host.Metadata.Generation
	ready, _ := resource.ReadyCondition(host.Status.Conditions)
	c.mu.Lock()
	handled, ok := c.probed[key]
	delete(c.probed, key)
	_, forced := c.requested[key]
	c.mu.Unlock()
	now := c.now()
	due, periodic := c.nextCheck(host)
	if !forced && ok && handled == generation && host.Status.ObservedGeneration == generation {
		if ready.Status != resource.ConditionTrue {
			return ReconcileResult{RequeueAfter: c.connectorRetry}, nil
		}
		if periodic {
			return ReconcileResult{RequeueAfter: max(due.Sub(now), time.Second)}, nil
		}
		return ReconcileResult{}, nil
	}
	if !forced && periodic && now.Before(due) {
		return ReconcileResult{RequeueAfter: due.Sub(now)}, nil
	}
	observed := host.Status.ObservedGeneration == generation && host.Status.LastObservedAt != nil
	since := ready.LastTransitionTime
	if observed {
		since = *host.Status.LastObservedAt
	}
	if periodic {
		since = due // waiting for the interval is not overdue
	}
	overdue := ready.Reason == resource.ReasonProbeOverdue
	if marker, can := c.hosts.(resource.HostProbeRepository); can && !overdue && !since.IsZero() && now.Sub(since) >= c.staleness {
		if err := marker.MarkHostProbe(ctx, resource.MarkHostProbeCommand{
			WorkspaceID:        key.WorkspaceID,
			ID:                 host.Metadata.ID,
			ExpectedGeneration: generation,
			Reason:             resource.ReasonProbeOverdue,
			Now:                now,
		}); err != nil &&
			!errors.Is(err, resource.ErrConflict) {
			return ReconcileResult{}, err
		}
		overdue = true
	}
	// Marked before asking, so an event that arrives meanwhile is kept.
	if forced {
		c.setRequested(key, true)
	}
	if !c.prober.RequestProbe(resource.ProbeRequest{Key: resource.HostKey{WorkspaceID: key.WorkspaceID, ID: host.Metadata.ID}, Urgent: !observed || forced}) {
		if forced {
			c.setRequested(key, false)
		}
		return ReconcileResult{RequeueAfter: probeRefusedRetry}, nil
	}
	if !observed && !overdue && !since.IsZero() {
		// Look again when the pending result becomes overdue.
		return ReconcileResult{RequeueAfter: max(c.staleness-now.Sub(since), time.Second)}, nil
	}
	return ReconcileResult{}, nil
}

func (c *HostController) setRequested(key ResourceKey, asked bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requested[key] = asked
}

// ProbeFinished implements resource.ProbeSink. ctx carries the Host's lease
// fence where leases are used.
func (c *HostController) ProbeFinished(ctx context.Context, host *resource.Host, observation resource.HostObservation) error {
	workspace, id, generation := host.Metadata.WorkspaceID, host.Metadata.ID, host.Metadata.Generation
	key := ResourceKey{Kind: HostResourceKind, WorkspaceID: workspace, ID: string(id)}
	if len(observation.TrustHostKeys) > 0 {
		// TOFU: pin first. Trust is part of the spec, so the generation
		// changes and the spec-changed event probes the Host again, this time
		// verifying against the pinned keys.
		err := c.hosts.TrustHostKeys(ctx, resource.TrustHostKeysCommand{
			WorkspaceID:      workspace,
			ID:               id,
			ExpectedRevision: host.Metadata.Revision,
			Fingerprints:     observation.TrustHostKeys,
			Replace:          false,
			Source:           "tofu",
			Now:              c.now(),
		})
		switch {
		case err == nil:
			c.countHostKeyEvent(host.Status.Conditions, "HostKeyTrusting")
		case !errors.Is(err, resource.ErrConflict) && !errors.Is(err, resource.ErrHostNotFound):
			return err
		}
		return nil
	}
	var err error
	for range probeWriteTries {
		// A conflict is another write of the Host, or a new generation, whose
		// result this is not: that one stays refused and is dropped.
		err = c.hosts.ObserveHost(ctx, resource.ObserveHostCommand{
			WorkspaceID:        workspace,
			ID:                 id,
			ExpectedGeneration: generation,
			Phase:              observation.Phase,
			Conditions:         observation.Conditions,
			Keys:               observation.ObservedHostKeys,
			Now:                c.now(),
		})
		if !errors.Is(err, resource.ErrConflict) {
			break
		}
	}
	if errors.Is(err, resource.ErrConflict) || errors.Is(err, resource.ErrHostNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	c.countHostKeyEvent(host.Status.Conditions, resource.ReadyReason(observation.Conditions))
	c.mu.Lock()
	if c.requested[key] { // an event still waiting for the prober stays
		delete(c.requested, key)
	}
	c.mu.Unlock()
	if c.wake != nil {
		c.mu.Lock()
		c.probed[key] = generation
		c.mu.Unlock()
		c.wake(key)
	}
	return nil
}

func sameConditions(current, expected []resource.Condition) bool {
	if len(current) != len(expected) {
		return false
	}
	for index := range expected {
		if current[index].Type != expected[index].Type || current[index].Status != expected[index].Status ||
			current[index].Reason != expected[index].Reason || current[index].Message != expected[index].Message {
			return false
		}
	}
	return true
}
