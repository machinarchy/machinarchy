package ssh

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Detached execution (AUDIT/10b §1.3). The launcher records a launch handle
// and starts the target with one short SSH session; the poller (poller.go)
// follows the command to its end. A worker slot is held only while a
// target launches.

const launchCallTimeout = 60 * time.Second

// launchDetached launches one committed target. A stop does not cut it off:
// the launch is bounded and the target is already committed.
func (a *Adapter) LaunchDetached(key resource.OperationKey, d resource.Dispatch) {
	persist := context.WithoutCancel(a.sink.Base())
	if a.deps.Executor == nil || a.detached == nil {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassDetachedUnsupported})
		return
	}
	// The lease ends only with the worker or when it cannot be kept. The launch
	// itself runs to its own timeout; only a wait for the database ends with it.
	lease, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
	ctx := context.WithoutCancel(lease)
	if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		return
	}
	a.launchTarget(ctx, lease, key, d.Operation, d.Target, 1)
	// Until here the poller leaves the target to the launcher.
	a.sink.ReleaseLease(persist, key, d.Target.HostID, d.Attempt)
}

// launchTarget launches one target. ctx is for the work on the host; lease ends
// a wait for the database.
//
//nolint:gocognit // predates the limit; split when next reworked
func (a *Adapter) launchTarget(ctx, lease context.Context, key resource.OperationKey, op *resource.Operation, spec resource.OperationTargetSpec, attempt int) {
	persist := context.WithoutCancel(ctx)
	fail := func(class resource.ErrorClass) {
		a.sink.Metrics.Launches.WithLabelValues("failed").Inc()
		a.sink.Complete(persist, key, spec.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	unsent := resource.LaunchHandle{Attempt: attempt}
	host, revision, errorClass, err := a.targetAccess(ctx, lease, key, op, spec)
	if a.launchWaitEnded(lease, persist, key, spec.HostID, err, unsent) {
		return
	}
	if errorClass != "" {
		fail(errorClass)
		return
	}
	settings := resource.ExecutionSettings{}
	if revision.Spec.Execution != nil {
		settings = *revision.Spec.Execution
	}
	// The executor picks the supervisor (ADR-075 §5); of the profile's
	// choices only "attached" still means something.
	if settings.Supervisor == resource.SupervisorAttached {
		fail("detached_disabled_by_profile")
		return
	}
	input, err := execInput(op.Spec.Task.Argv())
	if err != nil {
		fail(resource.ErrorClassLaunchInvalid)
		return
	}
	waiting, stopWaiting := a.launchLine(ctx)
	defer stopWaiting()
	hold, release, err := a.reserveSlot(waiting, key, op)
	if err != nil {
		state, result := notStarted(waiting, err)
		if state == "" {
			state, result = resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped}
		}
		a.sink.Complete(persist, key, spec.HostID, state, result)
		return
	}
	defer release()
	ctx, persist = hold(ctx), hold(persist)
	// A worker stop does not cut the upload off, as it does not cut off the
	// launch: the target is committed and the upload is bounded.
	err = a.sink.UntilAnswered(lease, key, op.Spec.Deadline, func() error { return a.ensureExecutor(ctx, key, host, revision) })
	if a.launchWaitEnded(lease, persist, key, spec.HostID, err, unsent) {
		return
	}
	if err != nil {
		if state, stateErr := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); stateErr != nil || state != resource.OperationCancelRequested {
			class := executorErrorClass(err)
			if class == "" {
				a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, spec.HostID, err)
				class, _ = notLaunched(err)
				if class == "" {
					class = resource.ErrorClassLaunchConnectionFailed
				}
			}
			fail(class)
			return
		}
	}
	if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
		a.sink.Complete(persist, key, spec.HostID, resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		return
	}
	launch := agentv1.ExecLaunch{Task: agentv1.TaskExecRun, Input: input, Detach: true, MaxOutputFileBytes: settings.MaxOutputFileBytes}
	handle := resource.LaunchHandle{Root: settings.StateRoot, Endpoint: host.Spec.AccessTarget.Endpoint, Attempt: attempt}
	var reply agentv1.ExecReply
	recorded := false
	// sendLaunch fails with ErrNoAnswer only before it sent the program. Each
	// try records a new handle: the command's time starts when it is sent.
	err = a.sink.UntilAnswered(lease, key, op.Spec.Deadline, func() (err error) {
		reply, recorded, err = a.sendLaunch(persist, key, op, host, revision, &handle, launch)
		return err
	})
	unconfirmed := func() {
		a.sink.Metrics.Launches.WithLabelValues("unconfirmed").Inc()
		a.recordLaunch(persist, key, spec.HostID, handle)
	}
	switch {
	case a.launchWaitEnded(lease, persist, key, spec.HostID, err, handle):
	case err != nil && !recorded:
		if !errors.Is(err, resource.ErrOperationFinished) && !errors.Is(err, resource.ErrOperationNotFound) {
			a.sink.Logger.Error("record detached launch failed", "operation_id", key.ID, "host_id", spec.HostID, "error", err)
		}
	case err != nil:
		if class, definite := notLaunched(err); definite {
			a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, spec.HostID, err)
			fail(class)
			return
		}
		// The connection failed somewhere during the launch: the command may
		// have started. Record an unconfirmed handle; the poller finds out.
		unconfirmed()
	case reply.Refusal != nil && reply.Refusal.Code != agentv1.RefusalBusy:
		fail(refusalClass(reply.Refusal))
	case reply.Refusal != nil || reply.State == agentv1.ExecStateMissing:
		unconfirmed()
	default:
		if handle.Mode = reply.Supervisor; handle.Mode == "" {
			handle.Mode = "adopted"
		}
		a.sink.Metrics.Launches.WithLabelValues("confirmed").Inc()
		a.recordLaunch(persist, key, spec.HostID, handle)
	}
}

// sendLaunch records handle for a launch that starts now and sends it. The
// unconfirmed handle is committed before anything is sent (recorded): a crash
// from there on leaves the poller to find out, and the target is never started
// a second time.
func (a *Adapter) sendLaunch(ctx context.Context, key resource.OperationKey, op *resource.Operation, host *resource.Host,
	revision *resource.AccessProfileRevision, handle *resource.LaunchHandle, launch agentv1.ExecLaunch) (reply agentv1.ExecReply, recorded bool, err error) {
	now := time.Now().UTC()
	deadline := now.Add(time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second)
	if op.Spec.Deadline != nil && op.Spec.Deadline.Before(deadline) {
		deadline = op.Spec.Deadline.UTC()
	}
	launch.TimeoutSeconds = int(deadline.Sub(now).Seconds() + 0.999)
	if launch.TimeoutSeconds < 1 {
		return reply, false, core.ErrDeadlineBeforeStart
	}
	handle.LaunchedAt, handle.Deadline = now, deadline
	if err := a.detached.RecordTargetLaunch(ctx, key.WorkspaceID, key.ID, host.Metadata.ID, *handle); err != nil {
		return reply, false, resource.NoAnswer(err)
	}
	// A launch already sent is not cut off when this worker stops or the
	// Operation is cancelled: killing it half-way leaves its outcome unknown.
	// It finishes (normally in about a second), and the poller then cancels
	// the command if the Operation was cancelled.
	callCtx, cancel := context.WithTimeout(ctx, launchCallTimeout)
	defer cancel()
	reply, err = a.deps.Executor.Exec(callCtx, host, revision, string(op.ID), agentv1.ExecRequest{
		OperationID: string(op.ID), TargetID: string(host.Metadata.ID), Attempt: handle.Attempt, Action: agentv1.ExecActionLaunch, Launch: &launch})
	a.sink.Metrics.Duration.Observe(time.Since(now).Seconds())
	return reply, true, err
}

// launchWaitEnded reports whether err is the end of a wait for the database
// before the launch, and records what that means. Nothing was sent.
func (a *Adapter) launchWaitEnded(lease, persist context.Context, key resource.OperationKey, hostID resource.ID, err error, handle resource.LaunchHandle) bool {
	if state, result, ended := waitEnded(err); ended {
		a.sink.Complete(persist, key, hostID, state, result)
		return true
	}
	if lease.Err() == nil || !errors.Is(err, resource.ErrNoAnswer) {
		return false
	}
	// The worker stops or lost the target. One with a launch handle, of this
	// launch or an earlier one, is the poller's; one whose lease is lost ends
	// as dispatch_lost.
	if a.sink.Base().Err() != nil && handle.Attempt <= 1 && handle.LaunchedAt.IsZero() {
		a.sink.Complete(persist, key, hostID, resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	}
	return true
}

// notLaunched reports whether err proves the command never reached the
// host (the session failed before it could start anything).
func notLaunched(err error) (resource.ErrorClass, bool) {
	switch {
	case errors.Is(err, resource.ErrSSHHostKey):
		return resource.ErrorClassLaunchHostKeyRejected, true
	case errors.Is(err, resource.ErrSSHAuth):
		return resource.ErrorClassLaunchAuthenticationFailed, true
	case errors.Is(err, resource.ErrSSHRefused):
		return resource.ErrorClassLaunchConnectionRefused, true
	case errors.Is(err, resource.ErrSSHNameNotResolved):
		return resource.ErrorClassHostNameNotResolved, true
	case errors.Is(err, resource.ErrHostAccessUnavailable):
		return resource.ErrorClassLaunchAccessUnavailable, true
	case errors.Is(err, resource.ErrHostAccessCapacity):
		return resource.ErrorClassLaunchConnectorAtCapacity, true
	case errors.Is(err, domain.ErrTargetNotAllowed):
		return resource.ErrorClassLaunchTargetNotAllowed, true
	case errors.Is(err, domain.ErrInvalidInput):
		return resource.ErrorClassLaunchInvalid, true
	}
	// An executor that could not be put there was sent nothing.
	if class := executorErrorClass(err); class != "" {
		return class, true
	}
	return "", false
}

// recordLaunch persists a launch handle, retrying transient errors, and
// reports whether it is stored.
func (a *Adapter) recordLaunch(ctx context.Context, key resource.OperationKey, hostID resource.ID, handle resource.LaunchHandle) bool {
	delay := 100 * time.Millisecond
	for attempt := 1; ; attempt++ {
		err := a.detached.RecordTargetLaunch(ctx, key.WorkspaceID, key.ID, hostID, handle)
		if err == nil {
			return true
		}
		if errors.Is(err, resource.ErrOperationFinished) || errors.Is(err, resource.ErrOperationNotFound) {
			return false
		}
		if attempt == 6 {
			a.sink.Logger.Error("record detached launch failed", "operation_id", key.ID, "host_id", hostID, "error", err)
			return false
		}
		time.Sleep(delay)
		delay *= 2
	}
}
