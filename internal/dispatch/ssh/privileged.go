package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A privileged task is marked in the signed request; the uploaded executor
// forwards it to the Host's root executor service and never runs it itself
// (ADR-075 §4). The service's allow list is the Host's veto, so the execution
// policy does not apply. It is sent once and never retried.

// RunPrivileged runs one committed privileged target.
func (a *Adapter) RunPrivileged(key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	ctx, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
	callCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(callCtx, key, cancel)
	sent := false
	state, result := resource.TargetState(""), (*resource.TargetResult)(nil)
	select {
	case a.factsSlots <- struct{}{}:
		defer func() { <-a.factsSlots }()
		state, result, sent = a.runPrivilegedInSlot(callCtx, key, d, host, revision)
	case <-callCtx.Done():
	}
	persist := context.WithoutCancel(ctx)
	report := func(state resource.TargetState, result *resource.TargetResult) {
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, state, result)
	}
	switch {
	case state != "":
		report(state, result)
	case a.sink.Base().Err() != nil:
		report(resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	case sent:
		// Cancelled after the request left: it may have run.
		report(resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassOutcomeUnknown})
	default:
		if current, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && current == resource.OperationCancelRequested {
			report(resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		}
	}
}

// runPrivilegedInSlot runs the target once an SSH slot is free.
func (a *Adapter) runPrivilegedInSlot(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (resource.TargetState, *resource.TargetResult, bool) {
	hold, release, err := a.reserveSlot(ctx, key, d.Operation)
	if err != nil {
		state, result := notStarted(ctx, err)
		return state, result, false
	}
	defer release()
	return a.runPrivilegedTarget(hold(ctx), key, d, host, revision)
}

// runPrivilegedTarget returns no state when ctx ended before an outcome; sent
// says the request may have reached the Host.
func (a *Adapter) runPrivilegedTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision) (state resource.TargetState, result *resource.TargetResult, sent bool) {
	op, hostID := d.Operation, host.Metadata.ID
	ended := func(state resource.TargetState, class resource.ErrorClass) (resource.TargetState, *resource.TargetResult, bool) {
		return state, &resource.TargetResult{ErrorClass: class}, sent
	}
	definition, err := op.Spec.Task.Definition()
	if err != nil || (!definition.ConfigItems && !op.Spec.Task.EmptyInput()) {
		return ended(resource.TargetFailed, resource.ErrorClassInvalidInput)
	}
	input := json.RawMessage(`{}`)
	if definition.ConfigItems {
		input = op.Spec.Task.Input
	}
	// Nothing of the task has been sent yet.
	notSent := func(err error) (resource.TargetState, *resource.TargetResult, bool) {
		if ctx.Err() != nil {
			return "", nil, false
		}
		if class := executorErrorClass(err); class != "" {
			return ended(resource.TargetFailed, class)
		}
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
		return ended(resource.TargetFailed, connectionErrorClass(err))
	}
	if err := a.ensureExecutor(ctx, key, host, revision); err != nil {
		return notSent(err)
	}
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	callCtx, cancel := context.WithTimeout(ctx, timeout+replyGrace)
	defer cancel()
	masker, err := a.masker(callCtx, host, revision, op.ID)
	if err != nil {
		return notSent(err)
	}
	defer masker.Wipe()
	if ctx.Err() != nil {
		return "", nil, false
	}
	bound := &core.TaskSecrets{Input: input}
	if definition.ConfigItems {
		var class resource.ErrorClass
		if bound, class = a.bindSecrets(callCtx, d, host, revision); class != "" {
			if ctx.Err() != nil {
				return "", nil, false
			}
			return ended(resource.TargetFailed, class)
		}
	}
	defer bound.Wipe()
	values := resource.NewValuesMasker(bound.Values)
	defer values.Wipe()
	sent = true
	reply, err := a.deps.Executor.ExecSecrets(callCtx, host, revision, string(op.ID), agentv1.ExecRequest{
		OperationID: string(op.ID), TargetID: string(hostID), Attempt: max(d.Attempt, 1), Action: agentv1.ExecActionLaunch, Privileged: true,
		Launch: &agentv1.ExecLaunch{Task: op.Spec.Task.Name, Input: bound.Input, TimeoutSeconds: op.Spec.Task.TimeoutSeconds}}, bound.Line)
	if ctx.Err() != nil {
		return "", nil, true
	}
	switch {
	case err != nil && errors.Is(callCtx.Err(), context.DeadlineExceeded):
		return ended(resource.TargetTimedOut, resource.ErrorClassTimeout)
	case err != nil && executorErrorClass(err) != "":
		return ended(resource.TargetFailed, executorErrorClass(err))
	case err != nil && refusedBeforeSending(err):
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
		return ended(resource.TargetFailed, connectionErrorClass(err))
	case err != nil:
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
		// An error about a reply could quote it.
		if !errors.Is(err, resource.ErrExecutorNoReply) && bound.Line == nil {
			a.sink.Logger.Warn("privileged task has no reply", "operation_id", key.ID, "host_id", hostID, "error", err)
		}
		return ended(resource.TargetInterrupted, resource.ErrorClassOutcomeUnknown)
	case reply.Refusal != nil:
		code := []byte(reply.Refusal.Code)
		values.Mask(code)
		a.recordRootExecutor(ctx, key, d.Target, string(code), "")
		// The same class an agent Host reports.
		return ended(resource.TargetFailed, resource.ErrorClass(code))
	case reply.TimedOut:
		return ended(resource.TargetTimedOut, resource.ErrorClassTimeout)
	case reply.Cancelled || reply.State != agentv1.ExecStateExited || reply.ExitCode == nil:
		return ended(resource.TargetInterrupted, resource.ErrorClassOutcomeUnknown)
	case *reply.ExitCode != 0:
		return ended(resource.TargetFailed, resource.ErrorClassExecutionFailed)
	case masker.Withholds():
		return ended(resource.TargetFailed, resource.ErrorClassOutputWithheld)
	}
	output := append([]byte(nil), reply.Output...)
	masker.Mask(output)
	if len(bound.Backed) > 0 {
		if output, err = resource.SanitizeConfigOutput(output, bound.Backed, values); err != nil {
			return ended(resource.TargetFailed, resource.ErrorClassInvalidResult)
		}
	}
	a.recordRootExecutor(ctx, key, d.Target, "", resource.RootExecutorVersion(output))
	state, class := resource.ConfigTaskOutcome(op.Spec.Task, string(output))
	if class == resource.ErrorClassInvalidResult {
		return ended(state, class)
	}
	return state, &resource.TargetResult{Output: string(output), ErrorClass: class}, sent
}

// refusedBeforeSending reports a connection failure that cannot have carried
// the request.
func refusedBeforeSending(err error) bool {
	return errors.Is(err, resource.ErrSSHHostKey) || errors.Is(err, resource.ErrSSHAuth) || errors.Is(err, resource.ErrSSHRefused) ||
		errors.Is(err, resource.ErrHostAccessUnavailable) || errors.Is(err, resource.ErrHostAccessCapacity) ||
		errors.Is(err, domain.ErrTargetNotAllowed) || errors.Is(err, domain.ErrInvalidInput)
}

// recordRootExecutor keeps what the outcome told about the service, for the
// Host's RootExecutor condition. A failure to keep it does not fail the task.
func (a *Adapter) recordRootExecutor(ctx context.Context, key resource.OperationKey, target resource.OperationTargetSpec, code, version string) {
	changed, err := a.sink.RecordRootExecutor(context.WithoutCancel(ctx), key.WorkspaceID, target, code, version)
	if err != nil {
		a.sink.Logger.Warn("record Host root executor failed", "host_id", target.HostID, "error", err)
	}
	if changed && a.deps.HostRechecker != nil {
		if err := a.deps.HostRechecker.RequestHostRecheck(context.WithoutCancel(ctx), key.WorkspaceID, target.HostID, "root-executor-changed"); err != nil {
			a.sink.Logger.Warn("queue Host recheck after a root executor change failed", "host_id", target.HostID, "error", err)
		}
	}
}
