package operationworker

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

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

// collectSSHFacts collects from the targets, sshFactsConcurrency at a time.
// A target stays Pending until its outcome is stored: if this worker stops,
// the next one collects again, which is safe because collecting only reads.
func (w *Worker) collectSSHFacts(ctx context.Context, key resource.OperationKey, op *resource.Operation, targets []sshFactsTarget) {
	if len(targets) == 0 {
		return
	}
	// Cancellation requested through another replica only shows in the store.
	collectCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go w.watchCancellation(collectCtx, key, cancel)
	slots := make(chan struct{}, sshFactsConcurrency)
	var wg sync.WaitGroup
	for _, target := range targets {
		select {
		case slots <- struct{}{}:
		case <-collectCtx.Done():
		}
		if collectCtx.Err() != nil {
			break // left Pending: resumed, or cancelled on the next pass
		}
		wg.Add(1)
		go func(target sshFactsTarget) {
			defer wg.Done()
			defer func() { <-slots }()
			defer w.isolateTargetPanic(ctx, key, target.host.Metadata.ID)
			w.collectSSHTarget(collectCtx, key, op, target)
		}(target)
	}
	wg.Wait()
}

func (w *Worker) collectSSHTarget(ctx context.Context, key resource.OperationKey, op *resource.Operation, target sshFactsTarget) {
	hostID := target.host.Metadata.ID
	finish := func(state resource.TargetState, result *resource.TargetResult) {
		w.completeTarget(context.WithoutCancel(ctx), key, hostID, state, result)
	}
	fail := func(class string) { finish(resource.TargetFailed, &resource.TargetResult{ErrorClass: class}) }
	connector, ok := w.deps.Connector.(FactsCollector)
	switch {
	case !ok || w.facts == nil:
		fail("facts_collector_unavailable")
		return
	case string(op.Spec.Capability.Input) != "{}":
		fail("invalid_input")
		return
	}
	callCtx, cancel := context.WithTimeout(ctx, time.Duration(op.Spec.Capability.TimeoutSeconds)*time.Second)
	defer cancel()
	reply, err := connector.CollectFacts(callCtx, target.host, target.revision, string(op.ID))
	if ctx.Err() != nil {
		return // cancelled or stopping: still Pending
	}
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			finish(resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "timeout"})
			return
		}
		w.recheckAfterHostKeyFailure(ctx, key.WorkspaceID, hostID, err)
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
	facts, err := decodeHostFacts(resource.AgentCommand{WorkspaceID: key.WorkspaceID, HostID: hostID}, output)
	if err == nil {
		err = facts.Validate(time.Now())
	}
	if err != nil {
		fail("invalid_facts")
		return
	}
	if err := w.facts.SaveHostFacts(context.WithoutCancel(ctx), facts); err != nil {
		w.deps.Logger.Warn("store SSH host facts failed", "operation_id", key.ID, "host_id", hostID, "error", err)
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
