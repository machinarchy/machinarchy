package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// system.facts is the one capability that also runs on SSH Hosts (ADR-057,
// amendment): the same executor and provider as on an agent Host (ADR-075).
// Nothing from the caller reaches the Host. The only change on it is the
// executor upload and the executor's own ledger and log, so like the agent's
// facts it does not depend on the execution policy.

// sshFactsConcurrency bounds the Hosts one Operation collects from at once.
const sshFactsConcurrency = 16

type sshFactsTarget struct {
	host     *resource.Host
	revision *resource.AccessProfileRevision
}

// CollectFacts collects from one target, sshFactsConcurrency at a time in
// this process.
func (a *Adapter) CollectFacts(ctx context.Context, key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	// Cancellation requested through another replica only shows in the store.
	collectCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(collectCtx, key, cancel)
	select {
	case a.factsSlots <- struct{}{}:
		defer func() { <-a.factsSlots }()
		a.collectSSHTarget(collectCtx, key, d, sshFactsTarget{host: host, revision: revision})
	case <-collectCtx.Done():
	}
	persist := context.WithoutCancel(ctx)
	switch {
	case a.sink.Base().Err() != nil:
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetInterrupted,
			&resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	case collectCtx.Err() != nil:
		if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
			a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled})
		}
	}
}

func (a *Adapter) collectSSHTarget(ctx context.Context, key resource.OperationKey, d resource.Dispatch, target sshFactsTarget) {
	op := d.Operation
	hostID := target.host.Metadata.ID
	finish := func(state resource.TargetState, result *resource.TargetResult) {
		a.sink.Complete(context.WithoutCancel(ctx), key, hostID, state, result)
	}
	fail := func(class resource.ErrorClass) {
		finish(resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	switch {
	case a.facts == nil:
		fail("facts_collector_unavailable")
		return
	case !op.Spec.Task.EmptyInput():
		fail(resource.ErrorClassInvalidInput)
		return
	}
	failed := func(err error) {
		if state, result, ended := waitEnded(err); ended {
			finish(state, result)
			return
		}
		if class := executorErrorClass(err); class != "" {
			fail(class)
			return
		}
		if errors.Is(err, resource.ErrExecutorNoReply) {
			fail("executor_no_reply")
			return
		}
		a.recheckAfterConnectionFailure(ctx, key.WorkspaceID, hostID, err)
		fail(connectionErrorClass(err))
	}
	hold, release, err := a.reserveSlot(ctx, key, op)
	if err != nil {
		if state, result := notStarted(ctx, err); state != "" {
			finish(state, result)
		}
		return
	}
	defer release()
	ctx = hold(ctx)
	// The upload has its own bound and is not part of the task's timeout.
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() error { return a.ensureExecutor(ctx, key, target.host, target.revision) })
	if err != nil {
		if ctx.Err() == nil {
			failed(err)
		}
		return // cancelled or stopping: the caller records it
	}
	masker, err := a.maskerWhenAnswered(ctx, key, op, target.host, target.revision)
	if err != nil {
		if ctx.Err() == nil {
			failed(err)
		}
		return
	}
	defer masker.Wipe()
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	var reply agentv1.ExecReply
	timedOut := false
	err = a.sink.UntilAnswered(ctx, key, op.Spec.Deadline, func() (err error) {
		callCtx, cancel := context.WithTimeout(ctx, timeout+replyGrace)
		defer cancel()
		reply, err = a.deps.Executor.Exec(callCtx, target.host, target.revision, string(op.ID), agentv1.ExecRequest{
			OperationID: string(op.ID), TargetID: string(hostID), Attempt: max(d.Attempt, 1), Action: agentv1.ExecActionLaunch,
			Launch: &agentv1.ExecLaunch{Task: agentv1.CapabilitySystemFacts, Input: json.RawMessage(`{}`), TimeoutSeconds: op.Spec.Task.TimeoutSeconds}})
		timedOut = errors.Is(callCtx.Err(), context.DeadlineExceeded)
		return err
	})
	if ctx.Err() != nil {
		return
	}
	switch {
	case err != nil && timedOut:
		finish(resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout})
		return
	case err != nil:
		failed(err)
		return
	case reply.Refusal != nil:
		fail(refusalClass(reply.Refusal))
		return
	case reply.TimedOut:
		finish(resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout})
		return
	case reply.State != agentv1.ExecStateExited || reply.ExitCode == nil || *reply.ExitCode != 0:
		fail(resource.ErrorClassFactsCollectionFailed)
		return
	}
	// The reply is the Host's: its content is never logged. A credential it
	// echoes is masked before anything is stored.
	output := append([]byte(nil), reply.Output...)
	if masker.Withholds() {
		fail(resource.ErrorClassInvalidFacts)
		return
	}
	masker.Mask(output)
	facts, err := core.DecodeHostFacts(resource.AgentCommand{WorkspaceID: key.WorkspaceID, HostID: hostID}, output)
	if err == nil {
		err = facts.Validate(time.Now())
	}
	if err != nil {
		fail(resource.ErrorClassInvalidFacts)
		return
	}
	if err := a.facts.SaveHostFacts(context.WithoutCancel(ctx), facts); err != nil {
		a.sink.Logger.Warn("store SSH host facts failed", "operation_id", key.ID, "host_id", hostID, "error", err)
		fail(resource.ErrorClassFactsNotStored)
		return
	}
	finish(resource.TargetSucceeded, &resource.TargetResult{Output: string(output)})
}
