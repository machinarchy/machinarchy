package ssh

import (
	"context"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/runner"
)

// Detached execution (AUDIT/10b §1.3). The launcher records a launch handle
// and starts the target with one short SSH session; the poller (poller.go)
// follows the command to its end. A worker slot is held only while a
// target launches.

// RunnerConnector runs detached-runner commands; the SSH connector
// implements it.
type RunnerConnector interface {
	RunRunner(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID, command string) (string, error)
	// OutputMasker masks the output chunks of status replies (ADR-072 §2).
	OutputMasker(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (*resource.OutputMasker, error)
}

const launchCallTimeout = 60 * time.Second

// launchDetached launches one committed target. A stop does not cut it off:
// the launch is bounded and the target is already committed.
func (a *Adapter) LaunchDetached(key resource.OperationKey, d resource.Dispatch) {
	persist := context.WithoutCancel(a.sink.Base())
	connector, ok := a.deps.Connector.(RunnerConnector)
	if !ok || a.detached == nil {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetFailed, &resource.TargetResult{ErrorClass: "detached_unsupported"})
		return
	}
	ctx, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
	// The lease ends only with the worker or when it cannot be kept; the
	// launch itself runs to its own timeout.
	ctx = context.WithoutCancel(ctx)
	if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"})
		return
	}
	if host, revision, errorClass := a.targetAccess(persist, key, d.Target); errorClass == "" && a.deps.Executor != nil {
		a.ensureExecutor(persist, key, host, revision)
		if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
			a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"})
			return
		}
	}
	a.launchTarget(ctx, connector, key, d.Operation, d.Target, 1)
	// Until here the poller leaves the target to the launcher.
	a.sink.ReleaseLease(persist, key, d.Target.HostID, d.Attempt)
}

func (a *Adapter) launchTarget(ctx context.Context, connector RunnerConnector, key resource.OperationKey, op *resource.Operation, spec resource.OperationTargetSpec, attempt int) {
	persist := context.WithoutCancel(ctx)
	fail := func(class string) {
		a.sink.Metrics.Launches.WithLabelValues("failed").Inc()
		a.sink.Complete(persist, key, spec.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	host, err := a.deps.Hosts.GetHost(ctx, key.WorkspaceID, spec.HostID)
	if err != nil || host.Metadata.Generation != spec.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
		fail("host_snapshot_stale")
		return
	}
	profile, err := a.deps.Profiles.GetAccessProfile(ctx, key.WorkspaceID, spec.AccessProfileID)
	if err != nil || profile.DeletedAt != nil {
		fail("access_profile_unavailable")
		return
	}
	revision, err := a.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, spec.AccessProfileID, spec.AccessProfileRevision)
	if err != nil || !revision.Spec.Enabled {
		fail("access_profile_unavailable")
		return
	}
	settings := resource.ExecutionSettings{}
	if revision.Spec.Execution != nil {
		settings = *revision.Spec.Execution
	}
	mode := runner.ModeAuto
	switch settings.Supervisor {
	case resource.SupervisorAttached:
		fail("detached_disabled_by_profile")
		return
	case resource.SupervisorSystemd:
		mode = runner.ModeSystemd
	case resource.SupervisorSetsid:
		mode = runner.ModeSetsid
	}
	now := time.Now().UTC()
	deadline := now.Add(time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second)
	if op.Spec.Deadline != nil && op.Spec.Deadline.Before(deadline) {
		deadline = op.Spec.Deadline.UTC()
	}
	timeout := int(deadline.Sub(now).Seconds() + 0.999)
	if timeout < 1 {
		a.sink.Complete(persist, key, spec.HostID, resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "operation_deadline_exceeded"})
		return
	}
	command, err := runner.LaunchCommand(runner.LaunchRequest{Root: settings.StateRoot, Ref: runner.Ref{OperationID: string(op.ID), TargetID: string(spec.HostID)},
		TimeoutSeconds: timeout, MaxFileBytes: settings.MaxOutputFileBytes, Mode: mode, Argv: op.Spec.Task.Argv()})
	if err != nil {
		fail("launch_invalid")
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
	output, err := connector.RunRunner(callCtx, host, revision, string(op.ID), command)
	cancel()
	a.sink.Metrics.Duration.Observe(time.Since(started).Seconds())
	if err != nil {
		if class, definite := notLaunched(err); definite {
			a.recheckAfterHostKeyFailure(ctx, key.WorkspaceID, spec.HostID, err)
			fail(class)
			return
		}
		// The connection failed somewhere during the launch: the command may
		// have started. Record an unconfirmed handle; the poller finds out.
		a.sink.Metrics.Launches.WithLabelValues("unconfirmed").Inc()
		a.recordLaunch(persist, key, spec.HostID, handle)
		return
	}
	launched, err := runner.ParseLaunch(output)
	var refused *runner.RefusedError
	switch {
	case errors.As(err, &refused) && refused.Code != "busy":
		fail("runner_" + refused.Code)
		return
	case err != nil:
		a.sink.Metrics.Launches.WithLabelValues("unconfirmed").Inc()
		a.recordLaunch(persist, key, spec.HostID, handle)
		return
	}
	handle.Mode, handle.Unit, handle.PID = string(launched.Mode), launched.Unit, launched.PID
	a.sink.Metrics.Launches.WithLabelValues("confirmed").Inc()
	a.recordLaunch(persist, key, spec.HostID, handle)
}

// notLaunched reports whether err proves the command never reached the
// host (the session failed before it could start anything).
func notLaunched(err error) (string, bool) {
	switch {
	case errors.Is(err, hostaccess.ErrHostKey):
		return "launch_host_key_rejected", true
	case errors.Is(err, hostaccess.ErrAuth):
		return "launch_authentication_failed", true
	case errors.Is(err, hostaccess.ErrRefused):
		return "launch_connection_refused", true
	case errors.Is(err, hostaccess.ErrUnavailable):
		return "launch_access_unavailable", true
	case errors.Is(err, hostaccess.ErrCapacity):
		return "launch_connector_at_capacity", true
	case errors.Is(err, domain.ErrTargetNotAllowed):
		return "launch_target_not_allowed", true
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
