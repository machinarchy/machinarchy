package ssh

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/hostaccess/collector"
)

// system.facts is the one capability that also runs on SSH Hosts (ADR-057,
// amendment): the connector runs its built-in collector. Nothing from the
// caller reaches the Host and nothing on it changes, so like the agent's
// facts it does not depend on the execution policy.

// FactsCollector runs the built-in fact collector on an SSH Host.
type FactsCollector interface {
	CollectFacts(ctx context.Context, host *resource.Host, profile *resource.AccessProfileRevision, operationID string) (string, error)
}

// sshFactsConcurrency bounds the Hosts one Operation collects from at once.
const sshFactsConcurrency = 16

type sshFactsTarget struct {
	host     *resource.Host
	revision *resource.AccessProfileRevision
}

// collectSSHFacts collects from one target, sshFactsConcurrency at a time in
// this process.
func (a *Adapter) CollectFacts(key resource.OperationKey, d resource.Dispatch, host *resource.Host, revision *resource.AccessProfileRevision) {
	ctx, release := a.sink.Lease(key, d.Target.HostID, func() int { return d.Attempt })
	defer release()
	// Cancellation requested through another replica only shows in the store.
	collectCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go a.sink.WatchCancellation(collectCtx, key, cancel)
	select {
	case a.factsSlots <- struct{}{}:
		defer func() { <-a.factsSlots }()
		a.collectSSHTarget(collectCtx, key, d.Operation, sshFactsTarget{host: host, revision: revision})
	case <-collectCtx.Done():
	}
	persist := context.WithoutCancel(ctx)
	switch {
	case a.sink.Base().Err() != nil:
		a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetInterrupted,
			&resource.TargetResult{ErrorClass: resource.ErrorClassWorkerStopped})
	case collectCtx.Err() != nil:
		if state, err := a.sink.Operations.GetOperationState(persist, key.WorkspaceID, key.ID); err == nil && state == resource.OperationCancelRequested {
			a.sink.Report(persist, key, d.Target.HostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"})
		}
	}
}

func (a *Adapter) collectSSHTarget(ctx context.Context, key resource.OperationKey, op *resource.Operation, target sshFactsTarget) {
	hostID := target.host.Metadata.ID
	finish := func(state resource.TargetState, result *resource.TargetResult) {
		a.sink.Complete(context.WithoutCancel(ctx), key, hostID, state, result)
	}
	fail := func(class string) { finish(resource.TargetFailed, &resource.TargetResult{ErrorClass: class}) }
	connector, ok := a.deps.Connector.(FactsCollector)
	switch {
	case !ok || a.facts == nil:
		fail("facts_collector_unavailable")
		return
	case !op.Spec.Task.EmptyInput():
		fail("invalid_input")
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Task.TimeoutSeconds)*time.Second)
	defer cancel()
	reply, err := connector.CollectFacts(callCtx, target.host, target.revision, string(op.ID))
	if ctx.Err() != nil {
		return // cancelled or stopping: the caller records it
	}
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			finish(resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "timeout"})
			return
		}
		a.recheckAfterHostKeyFailure(ctx, key.WorkspaceID, hostID, err)
		fail(sshFactsErrorClass(err))
		return
	}
	// The reply is the Host's: its content is never logged.
	reported, err := collector.Parse(reply, time.Now())
	if err != nil {
		fail("invalid_facts")
		return
	}
	output, err := json.Marshal(reported)
	if err != nil {
		fail("invalid_facts")
		return
	}
	facts, err := core.DecodeHostFacts(resource.AgentCommand{WorkspaceID: key.WorkspaceID, HostID: hostID}, output)
	if err == nil {
		err = facts.Validate(time.Now())
	}
	if err != nil {
		fail("invalid_facts")
		return
	}
	if err := a.facts.SaveHostFacts(context.WithoutCancel(ctx), facts); err != nil {
		a.sink.Logger.Warn("store SSH host facts failed", "operation_id", key.ID, "host_id", hostID, "error", err)
		fail("facts_not_stored")
		return
	}
	finish(resource.TargetSucceeded, &resource.TargetResult{Output: string(output)})
}

func sshFactsErrorClass(err error) string {
	switch {
	case errors.Is(err, hostaccess.ErrHostKey):
		return "host_key_rejected"
	case errors.Is(err, hostaccess.ErrAuth):
		return "authentication_failed"
	case errors.Is(err, hostaccess.ErrRefused):
		return "connection_refused"
	case errors.Is(err, hostaccess.ErrUnavailable):
		return "access_profile_unavailable"
	case errors.Is(err, hostaccess.ErrCapacity):
		return "connector_at_capacity"
	case errors.Is(err, domain.ErrTargetNotAllowed):
		return "target_not_allowed"
	}
	return "connection_failed"
}
