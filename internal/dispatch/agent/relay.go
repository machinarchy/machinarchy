package agent

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// Transport publishes signed commands to agents (the agent gateway).
type Transport interface {
	PublishCommand(ctx context.Context, cmd agentv1.Command) error
	CommandLifetime() time.Duration
}

// Bindings finds the agent bound to a managed host.
type Bindings interface {
	HostAgent(ctx context.Context, workspaceID int, hostID string) (*resource.Agent, error)
}

const (
	// defaultCapabilityResultGrace is added to the command lifetime and the
	// call's timeout before a target without a result becomes Lost.
	defaultCapabilityResultGrace = 2 * time.Minute
	capabilityRelayEvery         = 250 * time.Millisecond
	capabilityRelayBatch         = 100
	maxPublishBackoff            = 30 * time.Second
)

// Ready reports whether this process can run capability work.
func (a *Adapter) Ready() bool {
	return a.capabilities != nil && a.deps.Transport != nil && a.deps.Bindings != nil
}

// Dispatch records the command of one committed target; the relay publishes
// it.
func (a *Adapter) Dispatch(ctx context.Context, key resource.OperationKey, d resource.Dispatch) {
	op, hostID := d.Operation, d.Target.HostID
	fail := func(class string) {
		a.sink.Report(ctx, key, hostID, d.Attempt, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	if !a.Ready() {
		fail("agent_gateway_unavailable")
		return
	}
	agent, err := a.deps.Bindings.HostAgent(ctx, key.WorkspaceID, string(hostID))
	if errors.Is(err, resource.ErrHostNotBound) {
		fail("agent_not_bound")
		return
	}
	if err != nil {
		a.sink.Logger.Warn("read host agent binding failed", "operation_id", key.ID, "host_id", hostID, "error", err)
		return
	}
	commandID, err := resources.NewAgentCommandID()
	if err != nil {
		return
	}
	agentOperationID, err := resources.NewAgentOperationID()
	if err != nil {
		return
	}
	now := time.Now().UTC()
	lifetime := a.deps.Transport.CommandLifetime()
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	err = a.capabilities.DispatchCapabilityTarget(ctx, resource.AgentCommand{
		CommandID: commandID, OperationID: key.ID, HostID: hostID, WorkspaceID: key.WorkspaceID, AgentID: agent.ID, BindingEpoch: agent.BindingEpoch,
		AgentOperationID: agentOperationID, Type: resource.AgentCommandRequest, CreatedAt: now,
		ExpiresAt: now.Add(lifetime), ResultDueAt: now.Add(lifetime + timeout + a.deps.ResultGrace),
	})
	if errors.Is(err, resource.ErrOperationFinished) {
		return
	}
	if err != nil {
		a.sink.Logger.Warn("dispatch capability target failed", "operation_id", key.ID, "host_id", hostID, "error", err)
		return
	}
	a.sink.ReleaseLease(ctx, key, hostID, d.Attempt)
	a.nudgeRelay()
}

// nudgeRelay wakes the relay so a new command goes out at once.
func (a *Adapter) nudgeRelay() {
	select {
	case a.relayWake <- struct{}{}:
	default:
	}
}

// RunRelay publishes due commands and settles overdue targets
// until ctx ends. Every replica may run it: JetStream drops a duplicate
// publish of the same command ID, and the agent's replay ledger drops a
// duplicate command.
func (a *Adapter) RunRelay(ctx context.Context) {
	ticker := time.NewTicker(capabilityRelayEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-a.relayWake:
		}
		a.relayTick(ctx)
	}
}

// relayTick is one pass of the relay. A panic in it (the gateway, the store)
// is logged and the next tick tries again, rather than ending the process.
func (a *Adapter) relayTick(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			a.sink.Metrics.Panics.Inc()
			a.sink.Logger.Error("capability relay panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	a.relayOnce(ctx)
	a.settleOverdue(ctx)
}

func (a *Adapter) relayOnce(ctx context.Context) {
	now := time.Now().UTC()
	commands, err := a.capabilities.ListDueAgentCommands(ctx, now, capabilityRelayBatch)
	if err != nil {
		if ctx.Err() == nil {
			a.sink.Logger.Warn("list agent commands failed", "error", err)
		}
		return
	}
	specs := map[resource.OperationKey]resource.TaskSpec{}
	for _, c := range commands {
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		if !now.Before(c.ExpiresAt) {
			// Never published while the agent would still accept it.
			if err := a.capabilities.ExpireAgentCommand(ctx, c.CommandID); err == nil && c.Type == resource.AgentCommandRequest {
				a.sink.Complete(ctx, key, c.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: "agent_command_undelivered"})
				a.sink.WakeOperation(key)
			}
			continue
		}
		// A request for a replaced or revoked binding is not sent. Cancel
		// commands still go to the agent that may be running the call.
		if c.Type == resource.AgentCommandRequest {
			current, err := a.capabilities.BindingCurrent(ctx, c)
			if err != nil {
				if ctx.Err() == nil {
					a.sink.Logger.Warn("check agent command binding failed", "command_id", c.CommandID, "error", err)
				}
				continue // retried on the next tick
			}
			if !current {
				if err := a.capabilities.ExpireAgentCommand(ctx, c.CommandID); err == nil {
					a.sink.Complete(ctx, key, c.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: "assignment_superseded"})
					a.sink.WakeOperation(key)
				}
				continue
			}
		}
		cmd := agentv1.Command{Type: agentv1.CommandType(c.Type), CommandID: c.CommandID, AgentID: c.AgentID,
			OperationID: c.AgentOperationID, IssuedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt}
		if c.Type == resource.AgentCommandRequest {
			spec, ok := specs[key]
			if !ok {
				op, err := a.sink.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
				if err != nil || op.Spec.Task.IsCommand() {
					continue // retried on the next tick
				}
				spec = op.Spec.Task
				specs[key] = spec
			}
			cmd.Capability, cmd.Input, cmd.TimeoutMillis = spec.Name, spec.Input, int64(spec.TimeoutSeconds)*1000
		}
		if err := a.deps.Transport.PublishCommand(ctx, cmd); err != nil {
			backoff := min(time.Duration(1<<min(c.Attempts, 5))*time.Second, maxPublishBackoff)
			if retryErr := a.capabilities.RetryAgentCommand(ctx, c.CommandID, now.Add(backoff)); retryErr != nil && ctx.Err() == nil {
				a.sink.Logger.Warn("record agent command retry failed", "command_id", c.CommandID, "error", retryErr)
			}
			continue
		}
		if err := a.capabilities.MarkAgentCommandPublished(ctx, c.CommandID, now); err != nil && !errors.Is(err, resource.ErrAgentCommandNotFound) {
			// Published but not recorded: the next tick publishes it again,
			// which JetStream deduplicates by command ID.
			a.sink.Logger.Warn("record agent command publish failed", "command_id", c.CommandID, "error", err)
		}
	}
}

// settleOverdue marks targets whose agent never answered as Lost.
func (a *Adapter) settleOverdue(ctx context.Context) {
	overdue, err := a.capabilities.ListOverdueCapabilityTargets(ctx, time.Now().UTC(), capabilityRelayBatch)
	if err != nil {
		if ctx.Err() == nil {
			// Without this scan no target ever becomes Lost: say so.
			a.sink.Logger.Warn("list overdue capability targets failed", "error", err)
		}
		return
	}
	for _, c := range overdue {
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		a.sink.Complete(ctx, key, c.HostID, resource.TargetLost, &resource.TargetResult{ErrorClass: "no_result"})
		a.sink.WakeOperation(key)
	}
}

// HandleResult stores an agent's result for its capability target and
// wakes the Operation controller. The gateway acknowledges
// a terminal result to the agent only after this returns nil (ADR-057).
func (a *Adapter) HandleResult(ctx context.Context, result agentv1.Result) error {
	if a.capabilities == nil {
		return errors.New("capability results are not stored by this process")
	}
	c, err := a.capabilities.GetAgentRequest(ctx, result.OperationID)
	if errors.Is(err, resource.ErrAgentCommandNotFound) {
		// Not an Operation of ours (or deleted): acknowledge so the agent stops.
		a.sink.Logger.Info("result for an unknown agent operation acknowledged", "agent_id", result.AgentID, "operation_id", result.OperationID)
		return nil
	}
	if err != nil {
		return err
	}
	if c.AgentID != result.AgentID {
		return errors.New("result from an agent the command was not sent to")
	}
	state, stored, terminal := targetOutcome(result)
	if !terminal {
		return nil // accepted: the target is already Running
	}
	facts, err := a.resultFacts(ctx, c, result)
	if err != nil {
		return err
	}
	packages, err := a.resultPackages(ctx, c, result)
	if err != nil {
		return err
	}
	key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
	stale, err := a.capabilities.StoreAgentResult(ctx, c, state, stored, facts, packages)
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		return err // not stored: no ack, the agent republishes
	}
	if stale {
		a.sink.Logger.Warn("agent result refused: the host binding was replaced or the agent revoked",
			"agent_id", result.AgentID, "operation_id", c.OperationID, "host_id", c.HostID)
	}
	a.sink.WakeOperation(key)
	return nil
}

// targetOutcome maps an agent result to a target state (ADR-057 §5).
func targetOutcome(result agentv1.Result) (resource.TargetState, *resource.TargetResult, bool) {
	stored := &resource.TargetResult{Output: string(result.Output), ErrorClass: result.Code}
	switch result.Status {
	case agentv1.StatusSucceeded:
		stored.ErrorClass = ""
		return resource.TargetSucceeded, stored, true
	case agentv1.StatusFailed, agentv1.StatusRejected:
		if stored.ErrorClass == "" {
			stored.ErrorClass = string(result.Status)
		}
		return resource.TargetFailed, stored, true
	case agentv1.StatusTimedOut:
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: "timeout"}, true
	case agentv1.StatusCancelled:
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"}, true
	case agentv1.StatusUnknown:
		// The agent cannot tell whether it ran; never retried.
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: "outcome_unknown"}, true
	default:
		return "", nil, false
	}
}

// resultFacts returns the facts a successful system.facts result reports for
// the command's Host, or nil. Output that cannot be used is logged (never its
// content) and dropped, so it does not hold back the result's
// acknowledgement; an error means storage failed and the agent should send the
// result again.
func (a *Adapter) resultFacts(ctx context.Context, c resource.AgentCommand, result agentv1.Result) (*resource.HostFacts, error) {
	// The result's capability is the agent's claim: it only avoids loading
	// the Operation for every other result.
	if a.facts == nil || result.Status != agentv1.StatusSucceeded || result.Capability != agentv1.CapabilitySystemFacts {
		return nil, nil
	}
	op, err := a.sink.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
	if errors.Is(err, resource.ErrOperationNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read the Operation of a facts result: %w", err)
	}
	if op.Spec.Task.Name != agentv1.CapabilitySystemFacts {
		return nil, nil
	}
	facts, err := core.DecodeHostFacts(c, result.Output)
	if err == nil {
		err = facts.Validate(time.Now())
	}
	if err != nil {
		a.sink.Logger.Warn("host facts rejected", "operation_id", c.OperationID, "host_id", c.HostID, "error", err)
		return nil, nil
	}
	return &facts, nil
}

// Cancel stores a cancel command for every agent still running a call of the
// Operation.
func (a *Adapter) Cancel(ctx context.Context, key resource.OperationKey) {
	if !a.Ready() {
		return
	}
	added, err := a.capabilities.AddCancelCommands(ctx, key.WorkspaceID, key.ID, time.Now().UTC(), a.deps.Transport.CommandLifetime())
	if err != nil {
		a.sink.Logger.Warn("record capability cancel commands failed", "operation_id", key.ID, "error", err)
		return
	}
	if added > 0 {
		a.nudgeRelay()
	}
}
