package ssh

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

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
	ctx, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
	// The lease ends only with the worker or when it cannot be kept; the
	// launch itself runs to its own timeout.
	ctx = context.WithoutCancel(ctx)
	if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		return
	}
	a.launchTarget(ctx, key, d.Operation, d.Target, 1)
	// Until here the poller leaves the target to the launcher.
	a.sink.ReleaseLease(persist, key, d.Target.HostID, d.Attempt)
}

//nolint:gocognit // predates the limit; split when next reworked
func (a *Adapter) launchTarget(ctx context.Context, key resource.OperationKey, op *resource.Operation, spec resource.OperationTargetSpec, attempt int) {
	persist := context.WithoutCancel(ctx)
	fail := func(class resource.ErrorClass) {
		a.sink.Metrics.Launches.WithLabelValues("failed").Inc()
		a.sink.Complete(persist, key, spec.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	host, err := a.deps.Hosts.GetHost(ctx, key.WorkspaceID, spec.HostID)
	if err != nil || host.Metadata.Generation != spec.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
		fail(resource.ErrorClassHostSnapshotStale)
		return
	}
	profile, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, spec.AccessProfileID)
	if err != nil || profile.DeletedAt != nil {
		fail(resource.ErrorClassAccessProfileUnavailable)
		return
	}
	revision, err := a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, spec.AccessProfileID, spec.AccessProfileRevision)
	if err != nil || !revision.Spec.Enabled {
		fail(resource.ErrorClassAccessProfileUnavailable)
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
	if err := a.ensureExecutor(ctx, key, host, revision); err != nil {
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
	now := time.Now().UTC()
	deadline := now.Add(time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second)
	if op.Spec.Deadline != nil && op.Spec.Deadline.Before(deadline) {
		deadline = op.Spec.Deadline.UTC()
	}
	timeout := int(deadline.Sub(now).Seconds() + 0.999)
	if timeout < 1 {
		a.sink.Complete(persist, key, spec.HostID, resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassOperationDeadlineExceeded})
		return
	}
	handle := resource.LaunchHandle{Root: settings.StateRoot, Endpoint: host.Spec.AccessTarget.Endpoint, LaunchedAt: now, Deadline: deadline, Attempt: attempt}
	// The unconfirmed handle is committed before anything is sent: a crash
	// from here on leaves the poller to find out, and the target is never
	// started a second time.
	if !a.recordLaunch(persist, key, spec.HostID, handle) {
		return
	}
	// A launch already sent is not cut off when this worker stops or the
	// Operation is cancelled: killing it half-way leaves its outcome unknown.
	// It finishes (normally in about a second), and the poller then cancels
	// the command if the Operation was cancelled.
	callCtx, cancel := context.WithTimeout(persist, launchCallTimeout)
	started := time.Now()
	reply, err := a.deps.Executor.Exec(callCtx, host, revision, string(op.ID), agentv1.ExecRequest{
		OperationID: string(op.ID), TargetID: string(spec.HostID), Attempt: attempt, Action: agentv1.ExecActionLaunch,
		Launch: &agentv1.ExecLaunch{Task: agentv1.TaskExecRun, Input: input, TimeoutSeconds: timeout, Detach: true,
			MaxOutputFileBytes: settings.MaxOutputFileBytes}})
	cancel()
	a.sink.Metrics.Duration.Observe(time.Since(started).Seconds())
	unconfirmed := func() {
		a.sink.Metrics.Launches.WithLabelValues("unconfirmed").Inc()
		a.recordLaunch(persist, key, spec.HostID, handle)
	}
	switch {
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
