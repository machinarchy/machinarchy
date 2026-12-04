// Package operationworker dispatches the target attempts of Operations: it
// does their remote work and reports the outcomes. The lifecycle belongs to
// the Operation controller (ADR-074).
package operationworker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
)

type Dependencies struct {
	// Operations must also implement resource.DispatchRepository.
	Operations resource.OperationStore
	Hosts      resource.HostRepository
	Profiles   interface {
		GetAccessProfile(context.Context, int, resource.ID) (*resource.AccessProfile, error)
		GetAccessProfileRevision(context.Context, int, resource.ID, uint64) (*resource.AccessProfileRevision, error)
	}
	Connector       hostaccess.HostConnector
	ExecutionPolicy func() domain.ExecutionPolicy
	// Leases coordinates detached pollers between replicas; nil for one.
	Leases resource.LeaseStore
	Logger *slog.Logger
	// Wake, when set, asks the controller to look at an Operation again;
	// Settle runs its step for what a stopping worker interrupted.
	Wake   func(resource.OperationKey)
	Settle func(context.Context, resource.OperationKey)
	// LeaseTTL is the target lease, renewed every quarter of it (default 2
	// minutes). It must match the controller's.
	LeaseTTL time.Duration
	// Registerer receives the worker's metrics; nil leaves them unexported.
	Registerer prometheus.Registerer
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
	// Detached runs need Operations to implement
	// resource.DetachedTargetRepository and Connector to implement
	// RunnerConnector.
	Poll PollConfig
}

// HostRechecker queues a reconcile of one Host.
type HostRechecker interface {
	RequestHostRecheck(ctx context.Context, workspaceID int, id resource.ID, reason string) error
}

// recheckInterval is the least time between two rechecks of the same Host:
// a bulk run against a changed host would otherwise write one event per
// target, and one pending reconcile is enough.
const recheckInterval = time.Minute

// recheckAfterHostKeyFailure asks for a reconcile of the Host when err is a
// host-key verification failure. It never fails the run.
func (w *Worker) recheckAfterHostKeyFailure(ctx context.Context, workspaceID int, hostID resource.ID, err error) {
	if w.deps.HostRechecker == nil || !errors.Is(err, hostaccess.ErrHostKey) {
		return
	}
	now := time.Now()
	w.mu.Lock()
	if last, ok := w.rechecked[hostID]; ok && now.Sub(last) < recheckInterval {
		w.mu.Unlock()
		return
	}
	if w.rechecked == nil {
		w.rechecked = map[resource.ID]time.Time{}
	}
	w.rechecked[hostID] = now
	w.mu.Unlock()
	if recheckErr := w.deps.HostRechecker.RequestHostRecheck(context.WithoutCancel(ctx), workspaceID, hostID, "host-key-rejected"); recheckErr != nil {
		w.deps.Logger.Warn("queue Host recheck after a host-key failure failed", "host_id", hostID, "error", recheckErr)
	}
}

type Worker struct {
	metrics *workerMetrics
	deps    Dependencies
	workers int
	mu      sync.Mutex
	// rechecked is when each Host was last queued for a recheck.
	rechecked map[resource.ID]time.Time
	owner     string
	progress  resource.DispatchRepository
	leaseTTL  time.Duration
	// base ends when the worker stops; remote work derives from it.
	base     context.Context
	stopBase context.CancelFunc
	// busy counts the reserved targets of each Operation; slots waits for
	// them. unsettled lists Operations with targets that ended while the
	// worker was stopping.
	busy      map[resource.ID]int
	slots     sync.WaitGroup
	stopping  bool
	unsettled map[resource.OperationKey]bool
	// factsSlots bounds concurrent SSH fact collections.
	factsSlots chan struct{}
	// detached persists detached-execution progress; nil disables it.
	detached resource.DetachedTargetRepository
	// capabilities stores agent commands; nil when Operations does not
	// implement it. relayWake nudges the command relay.
	capabilities resource.CapabilityRepository
	relayWake    chan struct{}
	// facts stores what hosts report about themselves; nil when Operations
	// does not implement it.
	facts resource.HostFactsRepository
	// attempts records the attempts of retried runs; nil disables retry.
	attempts resource.TargetAttemptRepository
}

func New(deps Dependencies, workers int) (*Worker, error) {
	if deps.Operations == nil || deps.Hosts == nil || deps.Profiles == nil || deps.Connector == nil || deps.ExecutionPolicy == nil || workers < 1 || workers > 128 {
		return nil, errors.New("operation worker requires persistence, connector, policy, and bounded workers")
	}
	progress, ok := deps.Operations.(resource.DispatchRepository)
	if !ok {
		return nil, errors.New("operation worker requires dispatch persistence")
	}
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.CapabilityResultGrace <= 0 {
		deps.CapabilityResultGrace = defaultCapabilityResultGrace
	}
	if deps.LeaseTTL <= 0 {
		deps.LeaseTTL = 2 * time.Minute
	}
	id, err := resource.NewResourceID()
	if err != nil {
		return nil, fmt.Errorf("generate Operation worker identity: %w", err)
	}
	w := &Worker{metrics: newWorkerMetrics(deps.Registerer), deps: deps, workers: workers, owner: string(id), progress: progress,
		leaseTTL: deps.LeaseTTL, busy: map[resource.ID]int{}, unsettled: map[resource.OperationKey]bool{},
		factsSlots: make(chan struct{}, sshFactsConcurrency), relayWake: make(chan struct{}, 1)}
	w.base, w.stopBase = context.WithCancel(context.Background())
	w.detached, _ = deps.Operations.(resource.DetachedTargetRepository)
	w.capabilities, _ = deps.Operations.(resource.CapabilityRepository)
	w.facts, _ = deps.Operations.(resource.HostFactsRepository)
	w.attempts, _ = deps.Operations.(resource.TargetAttemptRepository)
	return w, nil
}

// Start runs the detached poller and the agent command relay until ctx ends,
// then stops taking attempts, interrupts attached work and waits for it.
func (w *Worker) Start(ctx context.Context) error {
	if w == nil || ctx == nil {
		return errors.New("operation worker and context are required")
	}
	// owner_id is what this worker writes as the owner of target and poll
	// leases.
	w.deps.Logger.Info("operation worker started", "owner_id", w.owner, "workers", w.workers)
	var wg sync.WaitGroup
	if connector, ok := w.deps.Connector.(RunnerConnector); ok && w.detached != nil {
		wg.Add(1)
		go func() { defer wg.Done(); w.runPoller(ctx, connector) }()
	}
	if w.capabilityReady() {
		wg.Add(1)
		go func() { defer wg.Done(); w.runCapabilityRelay(ctx) }()
	}
	<-ctx.Done()
	w.mu.Lock()
	w.stopping = true
	for id := range w.busy {
		w.deps.Logger.Info("stopping with targets in flight", "operation_id", id)
	}
	w.mu.Unlock()
	w.stopBase()
	w.slots.Wait()
	wg.Wait()
	w.settle()
	return nil
}

// settle finishes what the stop interrupted, if the database still answers.
func (w *Worker) settle() {
	if w.deps.Settle == nil {
		return
	}
	w.mu.Lock()
	keys := make([]resource.OperationKey, 0, len(w.unsettled))
	for key := range w.unsettled {
		keys = append(keys, key)
	}
	w.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, key := range keys {
		w.deps.Settle(ctx, key)
	}
}

// isolateTargetPanic is deferred first in a goroutine that runs one target
// (an attached run or a detached launch). A panic there (a bug in a connector
// or a library) would otherwise end the whole process, since safeExecute only
// covers the goroutine of the Operation itself. The target fails as
// worker_panic and is never retried: the command may already have run. The
// siblings and the Operation carry on.
func (w *Worker) isolateTargetPanic(ctx context.Context, key resource.OperationKey, hostID resource.ID) {
	recovered := recover()
	if recovered == nil {
		return
	}
	w.metrics.panics.Inc()
	w.deps.Logger.Error("Operation target panicked", "operation_id", key.ID, "host_id", hostID,
		"panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
	w.completeTarget(context.WithoutCancel(ctx), key, hostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: "worker_panic"})
}

// runAttached runs one committed attempt of an attached run, and the
// further attempts a run marked with retry allows.
func (w *Worker) runAttached(key resource.OperationKey, d resource.Dispatch) {
	var attempt atomic.Int64
	attempt.Store(int64(d.Attempt))
	current := func() int { return int(attempt.Load()) }
	ctx, release := w.lease(key, d.Target.HostID, current)
	defer release()
	w.runAttachedTarget(ctx, key, d.Operation, d.Target, &attempt)
	if w.base.Err() != nil {
		// Stopping: whatever ran is unknown. A recorded outcome stays.
		w.report(context.WithoutCancel(ctx), key, d.Target.HostID, current(), resource.TargetInterrupted,
			&resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	}
}

// attachedStopped reports whether no further attempt may start.
func (w *Worker) attachedStopped(ctx context.Context, key resource.OperationKey, op *resource.Operation) bool {
	if ctx.Err() != nil || (op.Spec.Deadline != nil && !time.Now().Before(*op.Spec.Deadline)) {
		return true
	}
	state, err := w.deps.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
	if err != nil {
		w.deps.Logger.Warn("read Operation state failed", "operation_id", key.ID, "error", err)
		return true
	}
	return state != resource.OperationRunning
}

// runAttachedTarget runs the command on one host and records the outcome. A
// run marked with retry (ADR-072 §3) may try again, up to its bounds; any other
// run executes once. When the worker stops mid-command or between attempts,
// the target is left for runAttached to finish as Interrupted.
func (w *Worker) runAttachedTarget(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	counted *atomic.Int64) {
	finish := func(state resource.TargetState, result *resource.TargetResult) {
		w.report(context.WithoutCancel(ctx), key, targetSpec.HostID, int(counted.Load()), state, result)
	}
	cancelled := func() { finish(resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"}) }
	host, revision, errorClass := w.targetAccess(ctx, key, targetSpec)
	if ctx.Err() != nil {
		return
	}
	if errorClass != "" {
		finish(resource.TargetFailed, &resource.TargetResult{ErrorClass: errorClass})
		return
	}
	if current, err := w.deps.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
		cancelled()
		return
	}
	retry := op.Spec.Retry
	if retry != nil && (w.attempts == nil || !w.recordAttempt(ctx, key, targetSpec.HostID, 1)) {
		retry = nil // An attempt that cannot be counted is the only one.
	}
	for attempt := 1; ; attempt++ {
		state, stored, retryable := w.runAttempt(ctx, key, op, targetSpec, host, revision)
		if ctx.Err() != nil {
			return
		}
		if current, err := w.deps.Operations.GetOperationState(context.WithoutCancel(ctx), key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
			cancelled()
			return
		}
		if retry != nil && retryable && attempt < retry.MaxAttempts {
			switch w.waitForAttempt(ctx, key, op, retry.Delay(attempt)) {
			case nextAttempt:
				var again bool
				if host, revision, again = w.mayRetry(ctx, key, op, targetSpec, attempt+1); again {
					counted.Store(int64(attempt + 1))
					continue
				}
				if ctx.Err() != nil {
					return
				}
				if current, err := w.deps.Operations.GetOperationState(context.WithoutCancel(ctx), key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
					cancelled()
					return
				}
			case cancelledWhileWaiting:
				cancelled()
				return
			case workerStopped:
				return
			case deadlineReached:
			}
		}
		finish(state, stored)
		return
	}
}

// targetAccess loads what a target needs to connect, as pinned at submit. A
// non-empty errorClass says why it must not connect.
func (w *Worker) targetAccess(ctx context.Context, key resource.OperationKey, targetSpec resource.OperationTargetSpec) (*resource.Host, *resource.AccessProfileRevision, string) {
	host, hostErr := w.deps.Hosts.GetHost(ctx, key.WorkspaceID, targetSpec.HostID)
	if hostErr != nil || host.Metadata.Generation != targetSpec.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
		return nil, nil, "host_snapshot_stale"
	}
	profile, profileErr := w.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, targetSpec.AccessProfileID)
	if profileErr != nil || profile.DeletedAt != nil {
		return nil, nil, "access_profile_unavailable"
	}
	revision, revisionErr := w.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, targetSpec.AccessProfileID, targetSpec.AccessProfileRevision)
	if revisionErr != nil || !revision.Spec.Enabled {
		return nil, nil, "access_profile_unavailable"
	}
	return host, revision, ""
}

// runAttempt executes the program once. retryable says the failure is one a
// marked run may try again.
func (w *Worker) runAttempt(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	host *resource.Host, revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult, bool) {
	commandCtx, commandCancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second)
	defer commandCancel()
	// The Operation deadline bounds all attempts of a retried run.
	if op.Spec.Retry != nil && op.Spec.Deadline != nil {
		var deadlineCancel context.CancelFunc
		commandCtx, deadlineCancel = context.WithDeadline(commandCtx, *op.Spec.Deadline)
		defer deadlineCancel()
	}
	watchCtx, stopWatching := context.WithCancel(context.Background())
	defer stopWatching()
	go w.watchCancellation(watchCtx, key, commandCancel)
	started := time.Now()
	result, runErr := w.deps.Connector.Execute(commandCtx, host, revision, string(op.ID), op.Spec.Task.Argv())
	w.metrics.duration.Observe(time.Since(started).Seconds())
	timedOut := errors.Is(commandCtx.Err(), context.DeadlineExceeded)
	if ctx.Err() != nil {
		return "", nil, false
	}
	switch {
	case runErr != nil && timedOut:
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "timeout"}, !neverRetried(runErr)
	case runErr != nil:
		w.recheckAfterHostKeyFailure(ctx, key.WorkspaceID, targetSpec.HostID, runErr)
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: "remote_execution_failed"}, transientFailure(runErr)
	}
	code := result.ExitCode
	stored := &resource.TargetResult{Stdout: result.Stdout, Stderr: result.Stderr, ExitCode: &code}
	if code != 0 {
		return resource.TargetFailed, stored, true
	}
	return resource.TargetSucceeded, stored, false
}

// transientFailure reports a failure to reach or finish on the host that
// another attempt may not meet. Anything unknown is not retried.
func transientFailure(err error) bool {
	if neverRetried(err) {
		return false
	}
	return errors.Is(err, hostaccess.ErrRefused) || errors.Is(err, hostaccess.ErrCapacity) ||
		errors.Is(err, hostaccess.ErrConnection) || errors.Is(err, hostaccess.ErrTimeout)
}

// neverRetried reports a refusal that repeating cannot change, or must not.
func neverRetried(err error) bool {
	return errors.Is(err, hostaccess.ErrHostKey) || errors.Is(err, hostaccess.ErrAuth) ||
		errors.Is(err, hostaccess.ErrUnavailable) || errors.Is(err, domain.ErrTargetNotAllowed) ||
		errors.Is(err, context.Canceled)
}

type waitOutcome int

const (
	nextAttempt waitOutcome = iota
	cancelledWhileWaiting
	deadlineReached
	workerStopped
)

// waitForAttempt waits before another attempt. The target keeps its slot.
func (w *Worker) waitForAttempt(ctx context.Context, key resource.OperationKey, op *resource.Operation, delay time.Duration) waitOutcome {
	if op.Spec.Deadline != nil && !time.Now().Add(delay).Before(*op.Spec.Deadline) {
		return deadlineReached
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelled := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		w.watchCancellation(waitCtx, key, func() { close(cancelled) })
	}()
	defer func() { cancel(); <-done }()
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nextAttempt
	case <-cancelled:
		return cancelledWhileWaiting
	case <-ctx.Done():
		return workerStopped
	}
}

// mayRetry checks again, right before an attempt, everything that could have
// changed during the wait, and counts the attempt.
func (w *Worker) mayRetry(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	attempt int) (*resource.Host, *resource.AccessProfileRevision, bool) {
	if w.attachedStopped(ctx, key, op) || op.Spec.Task.CheckPolicy(w.deps.ExecutionPolicy()) != nil {
		return nil, nil, false
	}
	host, revision, errorClass := w.targetAccess(ctx, key, targetSpec)
	if errorClass == "" {
		// A profile disabled since the submit has a new current revision; the
		// pinned one still says enabled.
		profile, err := w.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, targetSpec.AccessProfileID)
		if err != nil {
			errorClass = "access_profile_unavailable"
		} else if current, err := w.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, profile.ID, profile.CurrentRevision); err != nil || !current.Spec.Enabled {
			errorClass = "access_profile_unavailable"
		}
	}
	if errorClass != "" {
		w.deps.Logger.Info("run not retried", "operation_id", key.ID, "host_id", targetSpec.HostID, "reason", errorClass)
		return nil, nil, false
	}
	return host, revision, w.recordAttempt(ctx, key, targetSpec.HostID, attempt)
}

func (w *Worker) recordAttempt(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int) bool {
	err := w.attempts.SetTargetAttempts(ctx, key.WorkspaceID, key.ID, hostID, attempt)
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		w.deps.Logger.Warn("record Operation target attempt failed", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
	return err == nil
}

func (w *Worker) watchCancellation(ctx context.Context, key resource.OperationKey, cancel context.CancelFunc) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			state, err := w.deps.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
			if err == nil && state == resource.OperationCancelRequested {
				cancel()
				return
			}
		}
	}
}

// completeTarget records one target's outcome with a single-row write
// (AUDIT Q-02, Q-03). Because it no longer competes on the Operation
// revision, it cannot be starved by conflicts; transient database errors are
// retried with jittered backoff, and a result that still cannot be stored is
// logged with its real error. A terminal target or Operation is final.
func (w *Worker) completeTarget(ctx context.Context, key resource.OperationKey, hostID resource.ID, state resource.TargetState, result *resource.TargetResult) {
	w.report(ctx, key, hostID, 0, state, result)
}

// report is completeTarget for one attempt (0: any): the outcome of an
// earlier attempt is refused.
func (w *Worker) report(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int, state resource.TargetState, result *resource.TargetResult) {
	delay := 50 * time.Millisecond
	for try := 1; ; try++ {
		var err error
		if attempt == 0 {
			err = w.deps.Operations.UpdateOperationTarget(ctx, key.WorkspaceID, key.ID, hostID, state, result)
		} else {
			err = w.progress.CompleteTargetAttempt(ctx, key.WorkspaceID, key.ID, hostID, attempt, state, result)
		}
		if err == nil {
			w.metrics.targets.WithLabelValues(string(state)).Inc()
		}
		if err == nil || errors.Is(err, resource.ErrOperationFinished) || errors.Is(err, resource.ErrOperationNotFound) {
			return
		}
		if try == 6 || ctx.Err() != nil {
			w.deps.Logger.Error("persist Operation target result failed", "operation_id", key.ID, "host_id", hostID,
				"target_state", state, "attempts", try, "error", err)
			return
		}
		timer := time.NewTimer(delay/2 + time.Duration(rand.Int64N(int64(delay)))) // #nosec G404 -- retry jitter only
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
		delay *= 2
	}
}
