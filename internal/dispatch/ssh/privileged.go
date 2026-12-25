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
func (a *Adapter) RunPrivileged(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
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
		if state, result, stopped := waitEnded(err); stopped {
			return state, result, false
		}
		if class := executorErrorClass(err); class != "" {
			return ended(resource.TargetFailed, class)
		}
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
		return ended(resource.TargetFailed, connectionErrorClass(err))
	}
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() error { return a.ensureExecutor(ctx, key, host, revision) })
	if err != nil {
		return notSent(err)
	}
	masker, err := a.maskerWhenAnswered(ctx, key, op, host, revision)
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
		if bound, class = a.bindSecrets(ctx, d, host, revision); class != "" {
			if ctx.Err() != nil {
				return "", nil, false
			}
			return ended(resource.TargetFailed, class)
		}
	}
	defer bound.Wipe()
	values := resource.NewValuesMasker(bound.Values)
	defer values.Wipe()
	reply, timedOut, err := a.sendPrivileged(ctx, key, d, host, revision, bound)
	// ErrNoAnswer and an ended wait say that the request did not leave.
	state, result, stopped := waitEnded(err)
	sent = !stopped && !errors.Is(err, resource.ErrNoAnswer)
	if ctx.Err() != nil {
		return "", nil, sent
	}
	switch {
	case stopped:
		return state, result, false
	case err != nil:
		return ended(a.privilegedFailure(ctx, key, hostID, err, timedOut, bound.Line != nil))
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

// privilegedFailure is the outcome of a request that got no reply. secret says
// that it carried secret values.
func (a *Adapter) privilegedFailure(ctx context.Context, key resource.OperationKey, hostID resource.ID, err error, timedOut, secret bool) (
	resource.TargetState, resource.ErrorClass) {
	if timedOut {
		return resource.TargetTimedOut, resource.ErrorClassTimeout
	}
	if class := executorErrorClass(err); class != "" {
		return resource.TargetFailed, class
	}
	a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
	if refusedBeforeSending(err) {
		return resource.TargetFailed, connectionErrorClass(err)
	}
	// An error about a reply could quote it.
	if !errors.Is(err, resource.ErrExecutorNoReply) && !secret {
		a.sink.Logger.Warn("privileged task has no reply", "operation_id", key.ID, "host_id", hostID, "error", err)
	}
	return resource.TargetInterrupted, resource.ErrorClassOutcomeUnknown
}

// sendPrivileged sends the request once. timedOut says its time limit passed.
func (a *Adapter) sendPrivileged(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host,
	revision *resource.AccessProfileRevision, bound *core.TaskSecrets) (reply agentv1.ExecReply, timedOut bool, err error) {
	op := d.Operation
	send := func() (err error) {
		callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second+replyGrace)
		defer cancel()
		reply, err = a.deps.Executor.ExecSecrets(callCtx, host, revision, string(op.ID), agentv1.ExecRequest{
			OperationID: string(op.ID), TargetID: string(host.Metadata.ID), Attempt: max(d.Attempt, 1), Action: agentv1.ExecActionLaunch, Privileged: true,
			Launch: &agentv1.ExecLaunch{Task: op.Spec.Task.Name, Input: bound.Input, TimeoutSeconds: op.Spec.Task.TimeoutSeconds}}, bound.Line)
		timedOut = errors.Is(callCtx.Err(), context.DeadlineExceeded)
		return err
	}
	if bound.Line != nil {
		// Secret values are not held while the database is away: whether this
		// Host may still have them would not be known when it is back.
		err = send()
		return reply, timedOut, err
	}
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, send)
	return reply, timedOut, err
}

// refusedBeforeSending reports a connection failure that cannot have carried
// the request.
func refusedBeforeSending(err error) bool {
	return errors.Is(err, resource.ErrSSHHostKey) || errors.Is(err, resource.ErrSSHAuth) || errors.Is(err, resource.ErrSSHRefused) ||
		errors.Is(err, resource.ErrSSHNameNotResolved) || errors.Is(err, resource.ErrHostAccessUnavailable) || errors.Is(err, resource.ErrHostAccessCapacity) ||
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
