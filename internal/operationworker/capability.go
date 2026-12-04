package operationworker

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources"
)

// Capability Operations (ADR-057): agent work goes through the same
// Operation model as SSH runs. Dispatch writes one durable command per
// target; a relay publishes it to the agent (PubAck-gated, Nats-Msg-Id =
// command ID); results are stored before the gateway acknowledges them; a
// target with no result by its due time becomes Lost. Once a command is
// stored, the target survives a controller restart.

// AgentTransport publishes signed commands to agents (the agent gateway).
type AgentTransport interface {
	PublishCommand(ctx context.Context, cmd agentv1.Command) error
	CommandLifetime() time.Duration
}

// AgentBindings finds the agent bound to a managed host.
type AgentBindings interface {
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

// capabilityReady reports whether this process can run capability work.
func (w *Worker) capabilityReady() bool {
	return w.capabilities != nil && w.deps.Agents != nil && w.deps.AgentBindings != nil
}

// dispatchTask runs one committed target of a task other than a program: an
// agent command, or a fact collection over SSH.
func (w *Worker) dispatchTask(key resource.OperationKey, d resource.Dispatch) {
	// Nothing here is cut off by a stop: the target is already committed.
	ctx := context.WithoutCancel(w.base)
	op, target, hostID := d.Operation, d.Target, d.Target.HostID
	fail := func(class string) {
		w.report(ctx, key, hostID, d.Attempt, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
	}
	current, err := w.deps.Operations.GetOperationState(ctx, key.WorkspaceID, key.ID)
	if err != nil {
		w.deps.Logger.Warn("read Operation state failed", "operation_id", key.ID, "error", err)
		return // never sent: it ends as dispatch_lost
	}
	if current == resource.OperationCancelRequested {
		w.report(ctx, key, hostID, d.Attempt, resource.TargetCancelled, &resource.TargetResult{ErrorClass: "cancelled"})
		return
	}
	host, err := w.deps.Hosts.GetHost(ctx, key.WorkspaceID, hostID)
	if err != nil || host.Metadata.Generation != target.HostGeneration || host.Spec.Presence != resource.PresenceManaged {
		fail("host_snapshot_stale")
		return
	}
	revision, err := w.deps.Profiles.GetAccessProfileRevision(ctx, key.WorkspaceID, target.AccessProfileID, target.AccessProfileRevision)
	if err != nil || !revision.Spec.Enabled {
		fail("access_profile_unavailable")
		return
	}
	if revision.Spec.Connector == resource.ConnectorSSH && op.Spec.Task.Name == agentv1.CapabilitySystemFacts {
		w.collectSSHFacts(key, d, host, revision)
		return
	}
	if revision.Spec.Connector != resource.ConnectorAgent {
		fail("not_an_agent_host")
		return
	}
	if !w.capabilityReady() {
		fail("agent_gateway_unavailable")
		return
	}
	agent, err := w.deps.AgentBindings.HostAgent(ctx, key.WorkspaceID, string(hostID))
	if errors.Is(err, resource.ErrHostNotBound) {
		fail("agent_not_bound")
		return
	}
	if err != nil {
		w.deps.Logger.Warn("read host agent binding failed", "operation_id", key.ID, "host_id", hostID, "error", err)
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
	lifetime := w.deps.Agents.CommandLifetime()
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	err = w.capabilities.DispatchCapabilityTarget(ctx, resource.AgentCommand{
		CommandID: commandID, OperationID: key.ID, HostID: hostID, WorkspaceID: key.WorkspaceID, AgentID: agent.ID, BindingEpoch: agent.BindingEpoch,
		AgentOperationID: agentOperationID, Type: resource.AgentCommandRequest, CreatedAt: now,
		ExpiresAt: now.Add(lifetime), ResultDueAt: now.Add(lifetime + timeout + w.deps.CapabilityResultGrace),
	})
	if errors.Is(err, resource.ErrOperationFinished) {
		return
	}
	if err != nil {
		w.deps.Logger.Warn("dispatch capability target failed", "operation_id", key.ID, "host_id", hostID, "error", err)
		return
	}
	w.releaseLease(ctx, key, hostID, d.Attempt)
	w.nudgeRelay()
}

// nudgeRelay wakes the relay so a new command goes out at once.
func (w *Worker) nudgeRelay() {
	select {
	case w.relayWake <- struct{}{}:
	default:
	}
}

// runCapabilityRelay publishes due commands and settles overdue targets
// until ctx ends. Every replica may run it: JetStream drops a duplicate
// publish of the same command ID, and the agent's replay ledger drops a
// duplicate command.
func (w *Worker) runCapabilityRelay(ctx context.Context) {
	ticker := time.NewTicker(capabilityRelayEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-w.relayWake:
		}
		w.relayTick(ctx)
	}
}

// relayTick is one pass of the relay. A panic in it (the gateway, the store)
// is logged and the next tick tries again, rather than ending the process.
func (w *Worker) relayTick(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			w.metrics.panics.Inc()
			w.deps.Logger.Error("capability relay panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	w.relayOnce(ctx)
	w.settleOverdue(ctx)
}

func (w *Worker) relayOnce(ctx context.Context) {
	now := time.Now().UTC()
	commands, err := w.capabilities.ListDueAgentCommands(ctx, now, capabilityRelayBatch)
	if err != nil {
		if ctx.Err() == nil {
			w.deps.Logger.Warn("list agent commands failed", "error", err)
		}
		return
	}
	specs := map[resource.OperationKey]resource.TaskSpec{}
	for _, c := range commands {
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		if !now.Before(c.ExpiresAt) {
			// Never published while the agent would still accept it.
			if err := w.capabilities.ExpireAgentCommand(ctx, c.CommandID); err == nil && c.Type == resource.AgentCommandRequest {
				w.completeTarget(ctx, key, c.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: "agent_command_undelivered"})
				w.wake(key)
			}
			continue
		}
		// A request for a replaced or revoked binding is not sent. Cancel
		// commands still go to the agent that may be running the call.
		if c.Type == resource.AgentCommandRequest {
			current, err := w.capabilities.BindingCurrent(ctx, c)
			if err != nil {
				if ctx.Err() == nil {
					w.deps.Logger.Warn("check agent command binding failed", "command_id", c.CommandID, "error", err)
				}
				continue // retried on the next tick
			}
			if !current {
				if err := w.capabilities.ExpireAgentCommand(ctx, c.CommandID); err == nil {
					w.completeTarget(ctx, key, c.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: "assignment_superseded"})
					w.wake(key)
				}
				continue
			}
		}
		cmd := agentv1.Command{Type: agentv1.CommandType(c.Type), CommandID: c.CommandID, AgentID: c.AgentID,
			OperationID: c.AgentOperationID, IssuedAt: c.CreatedAt, ExpiresAt: c.ExpiresAt}
		if c.Type == resource.AgentCommandRequest {
			spec, ok := specs[key]
			if !ok {
				op, err := w.deps.Operations.GetOperation(ctx, c.WorkspaceID, c.OperationID)
				if err != nil || op.Spec.Task.IsCommand() {
					continue // retried on the next tick
				}
				spec = op.Spec.Task
				specs[key] = spec
			}
			cmd.Capability, cmd.Input, cmd.TimeoutMillis = spec.Name, spec.Input, int64(spec.TimeoutSeconds)*1000
		}
		if err := w.deps.Agents.PublishCommand(ctx, cmd); err != nil {
			backoff := min(time.Duration(1<<min(c.Attempts, 5))*time.Second, maxPublishBackoff)
			if retryErr := w.capabilities.RetryAgentCommand(ctx, c.CommandID, now.Add(backoff)); retryErr != nil && ctx.Err() == nil {
				w.deps.Logger.Warn("record agent command retry failed", "command_id", c.CommandID, "error", retryErr)
			}
			continue
		}
		if err := w.capabilities.MarkAgentCommandPublished(ctx, c.CommandID, now); err != nil && !errors.Is(err, resource.ErrAgentCommandNotFound) {
			// Published but not recorded: the next tick publishes it again,
			// which JetStream deduplicates by command ID.
			w.deps.Logger.Warn("record agent command publish failed", "command_id", c.CommandID, "error", err)
		}
	}
}

// settleOverdue marks targets whose agent never answered as Lost.
func (w *Worker) settleOverdue(ctx context.Context) {
	overdue, err := w.capabilities.ListOverdueCapabilityTargets(ctx, time.Now().UTC(), capabilityRelayBatch)
	if err != nil {
		if ctx.Err() == nil {
			// Without this scan no target ever becomes Lost: say so.
			w.deps.Logger.Warn("list overdue capability targets failed", "error", err)
		}
		return
	}
	for _, c := range overdue {
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		w.completeTarget(ctx, key, c.HostID, resource.TargetLost, &resource.TargetResult{ErrorClass: "no_result"})
		w.wake(key)
	}
}

// HandleAgentResult stores an agent's result for its capability target and
// wakes the Operation controller. The gateway acknowledges
// a terminal result to the agent only after this returns nil (ADR-057).
func (w *Worker) HandleAgentResult(ctx context.Context, result agentv1.Result) error {
	if w.capabilities == nil {
		return errors.New("capability results are not stored by this process")
	}
	c, err := w.capabilities.GetAgentRequest(ctx, result.OperationID)
	if errors.Is(err, resource.ErrAgentCommandNotFound) {
		// Not an Operation of ours (or deleted): acknowledge so the agent stops.
		w.deps.Logger.Info("result for an unknown agent operation acknowledged", "agent_id", result.AgentID, "operation_id", result.OperationID)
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
	facts, err := w.resultFacts(ctx, c, result)
	if err != nil {
		return err
	}
	packages, err := w.resultPackages(ctx, c, result)
	if err != nil {
		return err
	}
	key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
	stale, err := w.capabilities.StoreAgentResult(ctx, c, state, stored, facts, packages)
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		return err // not stored: no ack, the agent republishes
	}
	if stale {
		w.deps.Logger.Warn("agent result refused: the host binding was replaced or the agent revoked",
			"agent_id", result.AgentID, "operation_id", c.OperationID, "host_id", c.HostID)
	}
	w.wake(key)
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
