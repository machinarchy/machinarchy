package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// runAttached runs one committed attempt of an attached run, and the
// further attempts a run marked with retry allows.
func (a *Adapter) RunAttached(key resource.OperationKey, d resource.Dispatch) {
	var attempt atomic.Int64
	attempt.Store(int64(d.Attempt))
	current := func() int { return int(attempt.Load()) }
	ctx, release := a.sink.Lease(key, d.Target.HostID, current)
	defer release()
	a.runAttachedTarget(ctx, key, d.Operation, d.Target, &attempt)
	if a.sink.Base().Err() != nil {
		// Stopping: whatever ran is unknown. A recorded outcome stays.
		a.sink.Report(context.WithoutCancel(ctx), key, d.Target.HostID, current(), resource.TargetInterrupted,
			&resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	}
}

// attachedStopped reports whether no further attempt may start.
func (a *Adapter) attachedStopped(ctx context.Context, key resource.OperationKey, op *resource.Operation) bool {
	if ctx.Err() != nil || (op.Spec.Deadline != nil && !time.Now().Before(*op.Spec.Deadline)) {
		return true
	}
	var state resource.OperationState
	err := a.sink.ReadUntilAnswered(ctx, ctx, key, op.Spec.Deadline, func(ctx context.Context) (err error) {
		state, err = a.sink.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
		return err
	})
	if err != nil {
		a.sink.Logger.Warn("read Operation state failed", "operation_id", key.ID, "error", err)
		return true
	}
	return state != resource.OperationRunning
}

// runAttachedTarget runs the command on one host and records the outcome. A
// run marked with retry (ADR-072 §3) may try again, up to its bounds; any other
// run executes once. When the worker stops mid-command or between attempts,
// the target is left for runAttached to finish as Interrupted.
//
//nolint:gocognit // predates the limit; split when next reworked
func (a *Adapter) runAttachedTarget(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	counted *atomic.Int64) {
	finish := func(state resource.TargetState, result *resource.TargetResult) {
		a.sink.Report(context.WithoutCancel(ctx), key, targetSpec.HostID, int(counted.Load()), state, result)
	}
	cancelled := func() {
		finish(resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
	}
	host, revision, errorClass, err := a.targetAccess(ctx, ctx, key, op, targetSpec)
	if ctx.Err() != nil {
		return
	}
	if state, result, ended := waitEnded(err); ended {
		finish(state, result)
		return
	}
	if errorClass != "" {
		finish(resource.TargetFailed, &resource.TargetResult{ErrorClass: errorClass})
		return
	}
	if current, err := a.sink.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
		cancelled()
		return
	}
	retry := op.Spec.Retry
	if retry != nil && (a.attempts == nil || !a.recordAttempt(ctx, key, targetSpec.HostID, 1)) {
		retry = nil // An attempt that cannot be counted is the only one.
	}
	for attempt := 1; ; attempt++ {
		state, stored, retryable := a.runAttempt(ctx, key, op, targetSpec, host, revision, attempt)
		if ctx.Err() != nil {
			return
		}
		// A program that ended before the cancel reached it keeps its exit code
		// and output, and is not tried again.
		stopped := cancelled
		if stored != nil && stored.ExitCode != nil {
			stopped = func() { finish(state, stored) }
		}
		if current, err := a.sink.Operations.GetOperationState(context.WithoutCancel(ctx), key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
			stopped()
			return
		}
		if retry != nil && retryable && attempt < retry.MaxAttempts {
			switch a.waitForAttempt(ctx, key, op, retry.Delay(attempt)) {
			case nextAttempt:
				var again bool
				if host, revision, again = a.mayRetry(ctx, key, op, targetSpec, attempt+1); again {
					counted.Store(int64(attempt + 1))
					continue
				}
				if ctx.Err() != nil {
					return
				}
				if current, err := a.sink.Operations.GetOperationState(context.WithoutCancel(ctx), key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
					stopped()
					return
				}
			case cancelledWhileWaiting:
				stopped()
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
// non-empty errorClass says why it must not connect; err is what a read failed
// with. A database that does not answer is asked again until lease ends or
// UntilAnswered gives up; a Host or entry that is gone or changed is not.
func (a *Adapter) targetAccess(ctx, lease context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec) (
	host *resource.Host, revision *resource.AccessProfileRevision, errorClass resource.ErrorClass, err error) {
	err = a.sink.ReadUntilAnswered(ctx, lease, key, op.Spec.Deadline, func(ctx context.Context) error {
		var err error
		errorClass = resource.ErrorClassHostSnapshotStale
		host, err = a.deps.Hosts.GetHost(ctx, key.WorkspaceID, targetSpec.HostID)
		if err != nil || host.Metadata.Generation != targetSpec.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
			return err
		}
		errorClass = resource.ErrorClassAccessProfileUnavailable
		profile, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, targetSpec.AccessProfileID)
		if err != nil || profile.DeletedAt != nil {
			return err
		}
		revision, err = a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, targetSpec.AccessProfileID, targetSpec.AccessProfileRevision)
		if err != nil || !revision.Spec.Enabled {
			return err
		}
		errorClass = ""
		return nil
	})
	return host, revision, errorClass, err
}

// replyGrace is how long after a task's timeout the executor may take to stop
// the program and reply.
const replyGrace = 20 * time.Second

// runAttempt executes the program once. retryable says the failure is one a
// marked run may try again.
func (a *Adapter) runAttempt(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	host *resource.Host, revision *resource.AccessProfileRevision, attempt int) (resource.TargetState, *resource.TargetResult, bool) {
	failed := func(class resource.ErrorClass, retryable bool) (resource.TargetState, *resource.TargetResult, bool) {
		return resource.TargetFailed, &resource.TargetResult{ErrorClass: class}, retryable
	}
	timedOutResult := func(retryable bool) (resource.TargetState, *resource.TargetResult, bool) {
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout}, retryable
	}
	// lost classifies a connection failure. launched says the launch call may
	// have carried the program: then only a refusal that cannot have carried it
	// is named, and anything else stays remote_execution_failed.
	lost := func(err error, launched bool) (resource.TargetState, *resource.TargetResult, bool) {
		if state, result, ended := waitEnded(err); ended {
			return state, result, false
		}
		if class := executorErrorClass(err); class != "" {
			// Only an unfinished upload may go better next time.
			return failed(class, errors.Is(err, resource.ErrExecutorInstall))
		}
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, targetSpec.HostID, err)
		class := resource.ErrorClassRemoteExecutionFailed
		if named := connectionErrorClass(err); !launched || (refusedBeforeSending(err) && named != resource.ErrorClassConnectionFailed) {
			class = named
		}
		if launched {
			a.sink.Logger.Warn("run could not be completed on the host", "operation_id", key.ID, "host_id", targetSpec.HostID, "error", err)
		}
		return failed(class, transientFailure(err))
	}
	// Everything below has a time limit: it starts with a free SSH slot.
	hold, release, err := a.reserveSlot(ctx, key, op)
	if err != nil {
		state, stored := notStarted(ctx, err)
		return state, stored, false
	}
	defer release()
	ctx = hold(ctx)
	// The upload has its own bound and is not part of the task's timeout.
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() error { return a.ensureExecutor(ctx, key, host, revision) })
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, false
		}
		return lost(err, false)
	}
	// Nothing starts for a run cancelled during the upload; the caller records
	// the cancel.
	if current, err := a.sink.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled}, false
	}
	input, err := execInput(op.Spec.Task.Argv())
	if err != nil {
		return failed(resource.ErrorClassLaunchInvalid, false)
	}
	masker, err := a.maskerWhenAnswered(ctx, key, op, host, revision)
	if err != nil {
		if ctx.Err() != nil {
			return "", nil, false
		}
		return lost(err, false)
	}
	defer masker.Wipe()
	var reply agentv1.ExecReply
	var timedOut bool
	// Exec fails with ErrNoAnswer only before it sent the program.
	runErr := a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() (err error) {
		reply, timedOut, err = a.execAttached(ctx, key, op, targetSpec, host, revision, input, attempt)
		return err
	})
	if ctx.Err() != nil {
		return "", nil, false
	}
	switch {
	case errors.Is(runErr, errNoTimeLeft):
		return timedOutResult(false)
	case runErr != nil && timedOut:
		return timedOutResult(!neverRetried(runErr))
	case runErr != nil:
		return lost(runErr, true)
	case reply.Refusal != nil:
		return failed(refusalClass(reply.Refusal), reply.Refusal.Code == agentv1.RefusalBusy)
	case reply.TimedOut:
		return timedOutResult(true)
	case reply.Cancelled || reply.State != agentv1.ExecStateExited || reply.ExitCode == nil:
		// The executor stopped the program because the session ended, or
		// cannot say what happened to it.
		return failed(resource.ErrorClassRemoteExecutionFailed, false)
	}
	code := *reply.ExitCode
	stored := &resource.TargetResult{Stdout: attachedOutput(masker, reply.Stdout), Stderr: attachedOutput(masker, reply.Stderr), ExitCode: &code}
	if code != 0 {
		return resource.TargetFailed, stored, true
	}
	return resource.TargetSucceeded, stored, false
}

var errNoTimeLeft = errors.New("the Operation deadline has passed")

// execAttached sends the program once and waits for its end, under a time limit
// that starts now. timedOut says the limit passed.
func (a *Adapter) execAttached(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	host *resource.Host, revision *resource.AccessProfileRevision, input json.RawMessage, attempt int) (reply agentv1.ExecReply, timedOut bool, err error) {
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	// The Operation deadline bounds all attempts of a retried run.
	if op.Spec.Retry != nil && op.Spec.Deadline != nil {
		if timeout = min(timeout, time.Until(*op.Spec.Deadline)); timeout <= 0 {
			return reply, false, errNoTimeLeft
		}
	}
	// The executor enforces the timeout; the context is the backstop.
	commandCtx, commandCancel := context.WithTimeout(ctx, timeout+replyGrace)
	defer commandCancel()
	// No deadline: watches cancellation until this attempt returns, even after ctx ends.
	watchCtx, stopWatching := context.WithCancel(context.Background())
	defer stopWatching()
	go a.sink.WatchCancellation(watchCtx, key, commandCancel) //nolint:contextcheck // cancellation is watched while the process shuts down
	started := time.Now()
	reply, err = a.deps.Executor.Exec(commandCtx, host, revision, string(op.ID), agentv1.ExecRequest{
		OperationID: string(op.ID), TargetID: string(targetSpec.HostID), Attempt: attempt, Action: agentv1.ExecActionLaunch,
		Launch: &agentv1.ExecLaunch{Task: agentv1.TaskExecRun, Input: input, TimeoutSeconds: int((timeout + time.Second - 1) / time.Second)}})
	a.sink.Metrics.Duration.Observe(time.Since(started).Seconds())
	return reply, errors.Is(commandCtx.Err(), context.DeadlineExceeded), err
}

// transientFailure reports a failure to reach or finish on the host that
// another attempt may not meet. Anything unknown is not retried.
func transientFailure(err error) bool {
	if neverRetried(err) {
		return false
	}
	return errors.Is(err, resource.ErrSSHRefused) || errors.Is(err, resource.ErrHostAccessCapacity) ||
		errors.Is(err, resource.ErrSSHConnection) || errors.Is(err, resource.ErrSSHTimeout) || errors.Is(err, resource.ErrSSHNameNotResolved)
}

// neverRetried reports a refusal that repeating cannot change, or must not.
func neverRetried(err error) bool {
	return errors.Is(err, resource.ErrSSHHostKey) || errors.Is(err, resource.ErrSSHAuth) ||
		errors.Is(err, resource.ErrHostAccessUnavailable) || errors.Is(err, domain.ErrTargetNotAllowed) ||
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
func (a *Adapter) waitForAttempt(ctx context.Context, key resource.OperationKey, op *resource.Operation, delay time.Duration) waitOutcome {
	if op.Spec.Deadline != nil && !time.Now().Add(delay).Before(*op.Spec.Deadline) {
		return deadlineReached
	}
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	cancelled := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.sink.WatchCancellation(waitCtx, key, func() { close(cancelled) })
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
func (a *Adapter) mayRetry(ctx context.Context, key resource.OperationKey, op *resource.Operation, targetSpec resource.OperationTargetSpec,
	attempt int) (*resource.Host, *resource.AccessProfileRevision, bool) {
	if a.attachedStopped(ctx, key, op) || op.Spec.Task.CheckPolicy(a.deps.ExecutionPolicy()) != nil {
		return nil, nil, false
	}
	host, revision, errorClass, err := a.targetAccess(ctx, ctx, key, op, targetSpec)
	if err == nil && errorClass == "" {
		// A profile disabled since the submit has a new current revision; the
		// pinned one still says enabled.
		enabled := false
		err = a.sink.ReadUntilAnswered(ctx, ctx, key, op.Spec.Deadline, func(ctx context.Context) error {
			profile, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, targetSpec.AccessProfileID)
			if err != nil {
				return err
			}
			current, err := a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, profile.ID, profile.CurrentRevision)
			enabled = err == nil && current.Spec.Enabled
			return err
		})
		if !enabled {
			errorClass = resource.ErrorClassAccessProfileUnavailable
		}
	}
	if err != nil || errorClass != "" {
		a.sink.Logger.Info("run not retried", "operation_id", key.ID, "host_id", targetSpec.HostID, "reason", errorClass, "error", err)
		return nil, nil, false
	}
	return host, revision, a.recordAttempt(ctx, key, targetSpec.HostID, attempt)
}

func (a *Adapter) recordAttempt(ctx context.Context, key resource.OperationKey, hostID resource.ID, attempt int) bool {
	err := a.attempts.SetTargetAttempts(ctx, key.WorkspaceID, key.ID, hostID, attempt)
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		a.sink.Logger.Warn("record Operation target attempt failed", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
	return err == nil
}
