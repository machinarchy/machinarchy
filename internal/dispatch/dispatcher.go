// Package dispatch does the remote work of Operations. The Operation controller
// decides that a target may run and commits that decision; this package then
// runs it once, over SSH or through the Host's agent, and records what
// happened. It limits how much runs at a time, separately for each kind of
// work. Deciding when an Operation starts or ends is not done here.
//
// See ADR-074.
package dispatch

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/dispatch/agent"
	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/dispatch/slots"
	"github.com/machinarchy/machinarchy/internal/dispatch/ssh"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The adapter types callers configure a Dispatcher with.
type (
	AgentTransport = agent.Transport
	AgentBindings  = agent.Bindings
	HostRechecker  = ssh.HostRechecker
	PollConfig     = ssh.PollConfig
)

type Dependencies struct {
	// Operations must also implement resource.DispatchRepository.
	Operations      resource.DispatchStore
	Hosts           resource.HostRepository
	Profiles        ssh.ProfileReader
	Connector       ssh.HostConnector
	ExecutionPolicy func() domain.ExecutionPolicy
	// Leases coordinates detached pollers between replicas; nil for one.
	Leases resource.LeaseStore
	Logger *slog.Logger
	// Wake, when set, asks the controller to look at an Operation again;
	// Settle runs its step for what a stopping dispatcher interrupted.
	Wake   func(resource.OperationKey)
	Settle func(context.Context, resource.OperationKey)
	// LeaseTTL is the target lease, renewed every quarter of it (default 2
	// minutes). It must match the controller's.
	LeaseTTL time.Duration
	// Registerer receives the execution metrics; nil leaves them unexported.
	Registerer prometheus.Registerer
	// Slots receives the per-class metrics; nil leaves them unexported.
	Slots *slots.Metrics
	// ItemSecrets resolves the secrets of configuration tasks on SSH Hosts.
	ItemSecrets ssh.ItemSecrets
	// AgentSecrets guards the secrets of configuration tasks on agent Hosts.
	AgentSecrets *agent.CommandSecrets
	// PlanSlots bounds the Operations of plans and applies (default 4).
	PlanSlots int
	// Agents and AgentBindings run capability Operations (ADR-057); both
	// nil in a process without the agent gateway, where such targets fail
	// with agent_gateway_unavailable.
	Agents        AgentTransport
	AgentBindings AgentBindings
	// CapabilityResultGrace is added to a command's lifetime and timeout
	// before a target without a result becomes Lost (default 2 minutes).
	CapabilityResultGrace time.Duration
	// HostRechecker, when set, is asked to reconcile a Host soon after a run
	// on it fails because its SSH host keys no longer match (AUDIT G-13C-01),
	// so Ready follows at once instead of at the next periodic scan.
	HostRechecker HostRechecker
	// Poll tunes the detached-target poller (zero values take defaults).
	Poll PollConfig
	// Executor runs SSH tasks (ADR-075); without one they fail.
	Executor ssh.Executor
}

// Dispatcher is the Operation controller's resource.Dispatcher.
type Dispatcher struct {
	deps    Dependencies
	sink    *core.Sink
	ssh     *ssh.Adapter
	agent   *agent.Adapter
	metrics *slots.Metrics
	// stopBase ends the context remote work derives from.
	stopBase context.CancelFunc

	mu      sync.Mutex
	classes map[slots.Class]*class
	// running waits for the reserved targets. unsettled lists Operations
	// with targets that ended while the dispatcher was stopping.
	running   sync.WaitGroup
	stopping  bool
	unsettled map[resource.OperationKey]bool
}

// class is the slots of one work class: at most limit Operations have targets
// of it in this process at a time; each runs its own concurrency.
type class struct {
	limit int
	// busy counts the reserved targets of each Operation; waiting is when an
	// Operation was first refused.
	busy    map[resource.ID]int
	waiting map[resource.ID]time.Time
}

// staleWait drops the wait of an Operation that never came back.
const staleWait = time.Hour

// New builds a dispatcher with runSlots slots for user runs.
func New(deps Dependencies, runSlots int) (*Dispatcher, error) {
	if deps.Operations == nil || deps.Hosts == nil || deps.Profiles == nil || deps.Connector == nil || deps.ExecutionPolicy == nil {
		return nil, errors.New("operation dispatcher requires persistence, connector and policy")
	}
	if deps.PlanSlots == 0 {
		deps.PlanSlots = slots.DefaultPlan
	}
	if err := errors.Join(slots.Check(slots.Run, runSlots), slots.Check(slots.Plan, deps.PlanSlots)); err != nil {
		return nil, fmt.Errorf("operation dispatcher: %w", err)
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.LeaseTTL <= 0 {
		deps.LeaseTTL = 2 * time.Minute
	}
	if deps.Slots == nil {
		deps.Slots = slots.NewMetrics(nil)
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate Operation dispatcher identity: %w", err)
	}
	d := &Dispatcher{deps: deps, metrics: deps.Slots, unsettled: map[resource.OperationKey]bool{}, classes: map[slots.Class]*class{
		slots.Run:  {limit: runSlots, busy: map[resource.ID]int{}, waiting: map[resource.ID]time.Time{}},
		slots.Plan: {limit: deps.PlanSlots, busy: map[resource.ID]int{}, waiting: map[resource.ID]time.Time{}},
	}}
	// No deadline: lives as long as the dispatcher, which cancels it with stopBase.
	base, stop := context.WithCancel(context.Background())
	d.stopBase = stop
	d.sink = &core.Sink{Operations: deps.Operations, Progress: deps.Operations, Owner: string(id), LeaseTTL: deps.LeaseTTL,
		Logger: deps.Logger, Metrics: core.NewMetrics(deps.Registerer), Wake: deps.Wake, Context: base}
	d.ssh, err = ssh.New(ssh.Dependencies{Sink: d.sink, Hosts: deps.Hosts, Profiles: deps.Profiles, Connector: deps.Connector,
		ExecutionPolicy: deps.ExecutionPolicy, Leases: deps.Leases, HostRechecker: deps.HostRechecker, Poll: deps.Poll, Executor: deps.Executor, ItemSecrets: deps.ItemSecrets})
	if err != nil {
		stop()
		return nil, err
	}
	d.agent, err = agent.New(agent.Dependencies{Sink: d.sink, Secrets: deps.AgentSecrets, Transport: deps.Agents, Bindings: deps.AgentBindings,
		ResultGrace: deps.CapabilityResultGrace, HostRechecker: deps.HostRechecker})
	if err != nil {
		stop()
		return nil, err
	}
	return d, nil
}

// DispatcherID implements resource.Dispatcher.
func (d *Dispatcher) DispatcherID() string { return d.sink.Owner }

// classOf is the work class of an Operation's targets.
func classOf(op *resource.Operation) slots.Class {
	if strings.HasPrefix(op.Spec.Task.Name, "config.") {
		return slots.Plan
	}
	return slots.Run
}

type slot struct {
	d     *Dispatcher
	class slots.Class
	id    resource.ID
}

// Reserve implements resource.Dispatcher.
func (d *Dispatcher) Reserve(op *resource.Operation) (resource.DispatchSlot, bool) {
	name := classOf(op)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.stopping {
		return nil, false
	}
	c, now := d.classes[name], time.Now()
	if c.busy[op.ID] == 0 {
		since, waited := c.waiting[op.ID]
		if len(c.busy) >= c.limit {
			d.metrics.Refused(name)
			if !waited {
				for id, at := range c.waiting {
					if now.Sub(at) > staleWait {
						delete(c.waiting, id)
					}
				}
				c.waiting[op.ID] = now
			}
			return nil, false
		}
		var wait time.Duration
		if waited {
			wait = now.Sub(since)
			delete(c.waiting, op.ID)
		}
		d.metrics.Waited(name, wait)
	}
	c.busy[op.ID]++
	d.running.Add(1)
	d.countBusy(name)
	return &slot{d: d, class: name, id: op.ID}, true
}

// countBusy updates the gauges; d.mu is held.
func (d *Dispatcher) countBusy(name slots.Class) {
	d.metrics.InUse(name, len(d.classes[name].busy))
	d.sink.Metrics.InProgress.Set(float64(len(d.classes[slots.Run].busy) + len(d.classes[slots.Plan].busy)))
}

func (s *slot) Release() {
	d := s.d
	d.mu.Lock()
	c := d.classes[s.class]
	if c.busy[s.id]--; c.busy[s.id] <= 0 {
		delete(c.busy, s.id)
	}
	d.countBusy(s.class)
	d.mu.Unlock()
	d.running.Done()
}

func (s *slot) Start(dispatch resource.Dispatch) {
	go func() {
		d := s.d
		key := resource.OperationKey{WorkspaceID: dispatch.Operation.WorkspaceID, ID: dispatch.Operation.ID}
		defer func() {
			d.mu.Lock()
			if d.stopping {
				d.unsettled[key] = true
			}
			d.mu.Unlock()
			s.Release()
			d.sink.WakeOperation(key)
		}()
		defer d.isolateTargetPanic(context.WithoutCancel(d.sink.Base()), key, dispatch.Target.HostID)
		d.run(key, dispatch)
	}()
}

func (d *Dispatcher) run(key resource.OperationKey, dispatch resource.Dispatch) {
	task := dispatch.Operation.Spec.Task
	switch {
	case !task.IsCommand():
		d.runTask(key, dispatch)
	case task.Detached():
		d.ssh.LaunchDetached(key, dispatch)
	default:
		d.ssh.RunAttached(key, dispatch)
	}
}

// taskID names a task on one kind of connector.
type taskID struct {
	connector resource.ConnectorKind
	task      string
}

// taskRunner runs one committed target of a task in this process. The context is
// the target's lease.
type taskRunner func(*ssh.Adapter, context.Context, resource.OperationKey, resource.Dispatch, *resource.Host, *resource.AccessProfileRevision)

// taskRunners lists the tasks, other than programs, that run over a held
// connection. Agent tasks are not listed: Enqueue sends them to the agent,
// which decides what exists.
var taskRunners = map[taskID]taskRunner{
	{resource.ConnectorSSH, resource.TaskExecutorPrepare}:  (*ssh.Adapter).PrepareExecutor,
	{resource.ConnectorSSH, resource.TaskExecutorLook}:     (*ssh.Adapter).LookAtExecutor,
	{resource.ConnectorSSH, agentv1.CapabilitySystemFacts}: (*ssh.Adapter).CollectFacts,
	{resource.ConnectorSSH, agentv1.TaskExecutorProbe}:     (*ssh.Adapter).RunPrivileged,
	{resource.ConnectorSSH, agentv1.TaskConfigObserve}:     (*ssh.Adapter).RunPrivileged,
	{resource.ConnectorSSH, agentv1.TaskConfigApply}:       (*ssh.Adapter).RunPrivileged,
}

// runTask runs one committed target of a task other than a program: one in
// taskRunners, or an agent command that Enqueue did not take.
func (d *Dispatcher) runTask(key resource.OperationKey, dispatch resource.Dispatch) {
	// No report is cut off by a stop: the target is already committed.
	ctx := context.WithoutCancel(d.sink.Base())
	op, target, hostID := dispatch.Operation, dispatch.Target, dispatch.Target.HostID
	fail := func(class resource.ErrorClass) {
		d.sink.Report(ctx, key, hostID, dispatch.Attempt, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	lease, release := d.sink.Lease(key, hostID, func() int { return dispatch.Attempt })
	defer release()
	var host *resource.Host
	var revision *resource.AccessProfileRevision
	var class resource.ErrorClass
	cancelled := false
	err := d.sink.ReadUntilAnswered(ctx, lease, key, op.Spec.Deadline, func(ctx context.Context) error {
		class = ""
		current, err := d.deps.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
		if err != nil {
			return err
		}
		if cancelled = current == resource.OperationCancelRequested; cancelled {
			return nil
		}
		class = resource.ErrorClassHostSnapshotStale
		host, err = d.deps.Hosts.GetHost(ctx, key.WorkspaceID, hostID)
		if err != nil || host.Metadata.Generation != target.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
			return err
		}
		class = resource.ErrorClassAccessProfileUnavailable
		revision, err = d.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, target.AccessProfileID, target.AccessProfileRevision)
		if err != nil || !revision.Spec.Enabled {
			return err
		}
		class = ""
		return nil
	})
	switch {
	case cancelled || errors.Is(err, core.ErrCancelledBeforeStart):
		d.sink.Report(ctx, key, hostID, dispatch.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		return
	case errors.Is(err, core.ErrDeadlineBeforeStart):
		d.sink.Report(ctx, key, hostID, dispatch.Attempt, resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassOperationDeadlineExceeded})
		return
	case err != nil && d.sink.Base().Err() != nil:
		d.sink.Report(ctx, key, hostID, dispatch.Attempt, resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
		return
	case err != nil && lease.Err() != nil:
		return // the lease is lost: never sent, it ends as dispatch_lost
	case class != "":
		fail(class)
		return
	case err != nil:
		d.deps.Logger.Warn("read Operation state failed", "operation_id", key.ID, "error", err)
		return // never sent: it ends as dispatch_lost
	}
	if run, ok := taskRunners[taskID{revision.Spec.Connector, op.Spec.Task.Name}]; ok {
		run(d.ssh, lease, key, dispatch, host, revision)
		return
	}
	// Every other task is an agent capability (ADR-081), unknown names
	// included: only an agent can serve it.
	if revision.Spec.Connector != resource.ConnectorAgent {
		fail(resource.ErrorClassNotAnAgentHost)
		return
	}
	// Enqueue takes every agent target it can serve.
	if !d.agent.Ready() {
		fail(resource.ErrorClassAgentGatewayUnavailable)
		return
	}
	fail(resource.ErrorClassHostSnapshotStale) // the Host changed since Enqueue looked
}

// Enqueue implements resource.Dispatcher for agent targets. A target it
// cannot serve for a lasting reason is left to run, which reports why.
func (d *Dispatcher) Enqueue(ctx context.Context, op *resource.Operation, target resource.OperationTargetSpec) (queued bool, err error) {
	if op.Spec.Task.IsCommand() || !d.agent.Ready() {
		return false, nil
	}
	revision, err := d.deps.Profiles.GetAccessProfileRevision(ctx, op.WorkspaceID, target.AccessProfileID, target.AccessProfileRevision)
	if errors.Is(err, resource.ErrAccessProfileNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read Access Profile: %w", err)
	}
	if !revision.Spec.Enabled || revision.Spec.Connector != resource.ConnectorAgent {
		return false, nil
	}
	host, err := d.deps.Hosts.GetHost(ctx, op.WorkspaceID, target.HostID)
	if errors.Is(err, resource.ErrHostNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read Host: %w", err)
	}
	if host.Metadata.Generation != target.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
		return false, nil
	}
	key := resource.OperationKey{WorkspaceID: op.WorkspaceID, ID: op.ID}
	defer d.sink.WakeOperation(key)
	defer func() {
		if recovered := recover(); recovered != nil {
			d.sink.Panic("Operation target panicked", recovered, "operation_id", key.ID, "host_id", target.HostID)
			d.sink.Complete(context.WithoutCancel(ctx), key, target.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerPanic})
			queued, err = true, nil
		}
	}()
	if err := d.agent.Enqueue(ctx, op, target.HostID); err != nil {
		return false, err
	}
	return true, nil
}

// CancelOperation implements resource.Dispatcher. Attached targets and fact
// collections watch the Operation's state themselves and detached ones are
// cancelled by the poller; agents need a command.
func (d *Dispatcher) CancelOperation(ctx context.Context, key resource.OperationKey) {
	if d.agent.Ready() {
		d.agent.Cancel(ctx, key)
	}
}

// HandleAgentResult stores an agent's result; the gateway acknowledges it
// only after this returns nil (ADR-057).
func (d *Dispatcher) HandleAgentResult(ctx context.Context, result agentv1.Result) error {
	return d.agent.HandleResult(ctx, result)
}

// Cancel requests cancellation of an Operation.
func (d *Dispatcher) Cancel(ctx context.Context, workspace domain.WorkspaceID, id resource.ID) (*resource.Operation, error) {
	for range 8 {
		op, err := d.deps.Operations.GetOperation(ctx, workspace, id)
		if err != nil {
			return nil, err
		}
		if op.Status.CancelAsked {
			return op, nil
		}
		expected := op.Revision
		if err = op.RequestCancel(time.Now()); err != nil {
			return nil, err
		}
		if err = d.deps.Operations.UpdateOperation(ctx, op, expected); err == nil {
			d.sink.WakeOperation(resource.OperationKey{WorkspaceID: workspace, ID: id})
			return op, nil
		}
		if !errors.Is(err, resource.ErrConflict) {
			return nil, fmt.Errorf("cancel Operation: %w", err)
		}
	}
	return nil, resource.ErrConflict
}

// Start runs the detached poller and the agent command sweep until ctx ends,
// then stops taking attempts, interrupts attached work and waits for it.
func (d *Dispatcher) Start(ctx context.Context) error {
	if d == nil || ctx == nil {
		return errors.New("operation dispatcher and context are required")
	}
	// owner_id is what this process writes as the owner of target and poll
	// leases. Operators and the HA harness search for this message.
	d.deps.Logger.Info("dispatcher started", "owner_id", d.sink.Owner,
		"run_slots", d.classes[slots.Run].limit, "plan_slots", d.classes[slots.Plan].limit)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); d.ssh.Poll(ctx) }()
	if d.agent.Ready() {
		wg.Add(1)
		go func() { defer wg.Done(); d.agent.RunSweep(ctx) }()
	}
	<-ctx.Done()
	d.mu.Lock()
	d.stopping = true
	for _, c := range d.classes {
		for id := range c.busy {
			d.deps.Logger.Info("stopping with targets in flight", "operation_id", id)
		}
	}
	d.mu.Unlock()
	d.stopBase()
	d.running.Wait()
	wg.Wait()
	d.settle() //nolint:contextcheck // settles after ctx is cancelled
	return nil
}

// settle finishes what the stop interrupted, if the database still answers.
func (d *Dispatcher) settle() {
	if d.deps.Settle == nil {
		return
	}
	d.mu.Lock()
	keys := make([]resource.OperationKey, 0, len(d.unsettled))
	for key := range d.unsettled {
		keys = append(keys, key)
	}
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, key := range keys {
		d.deps.Settle(ctx, key)
	}
}

// isolateTargetPanic is deferred first in the goroutine that runs one target.
// A panic there (a bug in a connector or a library) would otherwise end the
// whole process. The target fails as worker_panic and is never retried: the
// command may already have run. The siblings and the Operation carry on.
func (d *Dispatcher) isolateTargetPanic(ctx context.Context, key resource.OperationKey, hostID resource.ID) {
	recovered := recover()
	if recovered == nil {
		return
	}
	d.sink.Panic("Operation target panicked", recovered, "operation_id", key.ID, "host_id", hostID)
	d.sink.Complete(context.WithoutCancel(ctx), key, hostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerPanic})
}
