package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/dispatch/core"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Transport is what the adapter needs of the agent gateway. The gateway
// delivers the command rows by itself (ADR-082).
type Transport interface {
	CommandLifetime() time.Duration
	// CountUndeliverable records a command given up after its last send.
	CountUndeliverable(resource.AgentCommandType)
}

// Bindings finds the agent bound to a managed host.
type Bindings interface {
	HostAgent(ctx context.Context, workspaceID domain.WorkspaceID, hostID string) (*resource.Agent, error)
}

const (
	// defaultCapabilityResultGrace is added to the command lifetime and the
	// call's timeout before a target without a result becomes Lost.
	defaultCapabilityResultGrace = 2 * time.Minute
	commandSweepEvery            = 250 * time.Millisecond
	commandSweepBatch            = 100
)

// Ready reports whether this process can run capability work.
func (a *Adapter) Ready() bool {
	return a.capabilities != nil && a.deps.Transport != nil && a.deps.Bindings != nil
}

// Enqueue stores the command of one Pending target, which makes it Running in
// the same transaction; the gateway delivers it. A host without an agent
// fails the target.
func (a *Adapter) Enqueue(ctx context.Context, op *resource.Operation, hostID resource.ID) error {
	key := resource.OperationKey{WorkspaceID: op.WorkspaceID, ID: op.ID}
	agent, err := a.deps.Bindings.HostAgent(ctx, key.WorkspaceID, string(hostID))
	if errors.Is(err, resource.ErrHostNotBound) {
		a.sink.Complete(ctx, key, hostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassAgentNotBound})
		return nil
	}
	if err != nil {
		return fmt.Errorf("read host agent binding: %w", err)
	}
	if op.Spec.Task.Privileged() && !forwardsPrivileged(op.Spec.Task, agent.AgentVersion) {
		a.sink.Complete(ctx, key, hostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: resource.ErrorClassAgentVersionUnsupported})
		return nil
	}
	// The same classes an SSH Host reports when it may be sent nothing.
	if class := a.deps.Secrets.check(ctx, op, hostID); class != "" {
		a.sink.Complete(ctx, key, hostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
		return nil
	}
	commandID, err := resource.NewAgentCommandID()
	if err != nil {
		return err
	}
	agentOperationID, err := resource.NewAgentOperationID()
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	lifetime := a.deps.Transport.CommandLifetime()
	timeout := time.Duration(op.Spec.Task.TimeoutSeconds) * time.Second
	return a.capabilities.DispatchCapabilityTarget(ctx, resource.AgentCommand{
		CommandID: commandID, OperationID: key.ID, HostID: hostID, WorkspaceID: key.WorkspaceID, AgentID: agent.ID, BindingEpoch: agent.BindingEpoch,
		AgentOperationID: agentOperationID, Type: resource.AgentCommandRequest, CreatedAt: now,
		ExpiresAt: now.Add(lifetime), ResultDueAt: now.Add(lifetime + timeout + a.deps.ResultGrace),
	})
}

// RunSweep settles commands that must not be delivered any more and overdue
// targets until ctx ends. Every replica may run it.
func (a *Adapter) RunSweep(ctx context.Context) {
	ticker := time.NewTicker(commandSweepEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		a.sweepTick(ctx)
	}
}

// sweepTick is one pass. A panic in it (the store) is logged and the next
// tick tries again, rather than ending the process.
func (a *Adapter) sweepTick(ctx context.Context) {
	defer func() {
		if recovered := recover(); recovered != nil {
			a.sink.Metrics.Panics.Inc()
			a.sink.Logger.Error("agent command sweep panicked", "panic", fmt.Sprint(recovered), "stack", string(debug.Stack()))
		}
	}()
	a.settleCommands(ctx)
	a.settleOverdue(ctx)
}

// settleCommands applies the outcome of commands that will never be
// delivered (ADR-082 section 3), the same with every delivery engine.
func (a *Adapter) settleCommands(ctx context.Context) {
	now := time.Now().UTC()
	commands, err := a.capabilities.ListUnsettledAgentCommands(ctx, now, commandSweepBatch)
	if err != nil {
		if ctx.Err() == nil {
			a.sink.Logger.Warn("list unsettled agent commands failed", "error", err)
		}
		return
	}
	for _, c := range commands {
		superseded := false
		if c.Type == resource.AgentCommandRequest {
			current, err := a.capabilities.BindingCurrent(ctx, c)
			if err != nil {
				if ctx.Err() == nil {
					a.sink.Logger.Warn("check agent command binding failed", "command_id", c.CommandID, "error", err)
				}
				continue // retried on the next tick
			}
			superseded = !current
		}
		state := resource.AgentCommandExpired
		if now.Before(c.ExpiresAt) && c.Sends >= resource.MaxAgentSends {
			state = resource.AgentCommandUndeliverable
		}
		settled, err := a.capabilities.SettleAgentCommand(ctx, c, state)
		if err != nil || !settled {
			continue // delivered or sent again meanwhile, or retried
		}
		if state == resource.AgentCommandUndeliverable && a.deps.Transport != nil {
			a.deps.Transport.CountUndeliverable(c.Type)
		}
		if c.Type != resource.AgentCommandRequest {
			continue
		}
		var class resource.ErrorClass
		switch {
		case superseded:
			class = resource.ErrorClassAssignmentSuperseded
		case c.Sends == 0:
			class = resource.ErrorClassAgentCommandUndelivered // the agent cannot have it
		default:
			continue // it may be running: its result, or Lost when overdue
		}
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		a.sink.Complete(ctx, key, c.HostID, resource.TargetFailed, &resource.TargetResult{ErrorClass: class})
		a.sink.WakeOperation(key)
	}
}

// settleOverdue marks targets whose agent never answered as Lost.
func (a *Adapter) settleOverdue(ctx context.Context) {
	overdue, err := a.capabilities.ListOverdueCapabilityTargets(ctx, time.Now().UTC(), commandSweepBatch)
	if err != nil {
		if ctx.Err() == nil {
			// Without this scan no target ever becomes Lost: say so.
			a.sink.Logger.Warn("list overdue capability targets failed", "error", err)
		}
		return
	}
	for _, c := range overdue {
		key := resource.OperationKey{WorkspaceID: c.WorkspaceID, ID: c.OperationID}
		a.sink.Complete(ctx, key, c.HostID, resource.TargetLost, &resource.TargetResult{ErrorClass: resource.ErrorClassNoResult})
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
		if result.CatalogID != "" {
			return a.localRun(ctx, result)
		}
		if found, err := a.catalogResult(ctx, result); found || err != nil {
			return err
		}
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
	if _, _, terminal := targetOutcome(result); !terminal {
		return nil // accepted: the target is already Running
	}
	// Before anything of the result is kept (ADR-079 §4).
	task, err := a.sanitizeResult(ctx, c, &result)
	if err != nil {
		return err
	}
	state, stored, _ := targetOutcome(result)
	// A configuration task that ran can still have failed items.
	if task != nil && state == resource.TargetSucceeded {
		state, stored.ErrorClass = resource.ConfigTaskOutcome(*task, stored.Output)
		if stored.ErrorClass == resource.ErrorClassInvalidResult {
			stored.Output = ""
		}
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
	stale, err := a.capabilities.StoreAgentResult(ctx, resource.StoreAgentResultCommand{
		Command:  c,
		State:    state,
		Result:   stored,
		Facts:    facts,
		Packages: packages,
	})
	if err != nil && !errors.Is(err, resource.ErrOperationFinished) {
		return err // not stored: no ack, the agent republishes
	}
	if stale {
		a.sink.Logger.Warn("agent result refused: the host binding was replaced or the agent revoked",
			"agent_id", result.AgentID, "operation_id", c.OperationID, "host_id", c.HostID)
	} else if err == nil {
		a.recordResultRootExecutor(ctx, c, result)
	}
	a.sink.WakeOperation(key)
	return nil
}

// targetOutcome maps an agent result to a target state (ADR-057 §5).
func targetOutcome(result agentv1.Result) (resource.TargetState, *resource.TargetResult, bool) {
	stored := &resource.TargetResult{Output: string(result.Output), ErrorClass: resource.ErrorClass(result.Code)}
	switch result.Status {
	case agentv1.StatusSucceeded:
		stored.ErrorClass = ""
		return resource.TargetSucceeded, stored, true
	case agentv1.StatusFailed, agentv1.StatusRejected:
		if stored.ErrorClass == "" {
			stored.ErrorClass = resource.ErrorClass(result.Status)
		}
		return resource.TargetFailed, stored, true
	case agentv1.StatusTimedOut:
		return resource.TargetTimedOut, &resource.TargetResult{ErrorClass: resource.ErrorClassTimeout}, true
	case agentv1.StatusCancelled:
		return resource.TargetCancelled, &resource.TargetResult{ErrorClass: resource.ErrorClassCancelled}, true
	case agentv1.StatusUnknown:
		// The agent cannot tell whether it ran; never retried.
		return resource.TargetInterrupted, &resource.TargetResult{ErrorClass: resource.ErrorClassOutcomeUnknown}, true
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
	if _, err := a.capabilities.AddCancelCommands(ctx, key.WorkspaceID, key.ID, time.Now().UTC(), a.deps.Transport.CommandLifetime()); err != nil {
		a.sink.Logger.Warn("record capability cancel commands failed", "operation_id", key.ID, "error", err)
	}
}

// catalogResult stores the answer to a catalog.install or catalog.remove.
// false means the result answers neither.
func (a *Adapter) catalogResult(ctx context.Context, result agentv1.Result) (bool, error) {
	if a.catalogs == nil || !result.Status.Terminal() ||
		result.Capability != agentv1.CapabilityCatalogInstall && result.Capability != agentv1.CapabilityCatalogRemove {
		return false, nil
	}
	succeeded := result.Status == agentv1.StatusSucceeded
	found, err := a.catalogs.RecordConfigCatalogResult(ctx, result.AgentID, result.OperationID, succeeded, result.Code)
	if err != nil {
		return false, fmt.Errorf("store catalog result: %w", err)
	}
	if found && !succeeded {
		a.sink.Logger.Warn("agent refused a catalog command", "agent_id", result.AgentID, "operation_id", result.OperationID,
			"command", result.Capability, "code", result.Code)
	}
	return found, nil
}

// maxLocalItems bounds the item results kept of one local run.
const maxLocalItems = 200

// localRun stores a run the agent made on its own from a catalog. The agent
// repeats it until acknowledged, so it is stored once. A run of a catalog the
// agent does not hold is acknowledged and dropped.
func (a *Adapter) localRun(ctx context.Context, result agentv1.Result) error {
	if a.catalogs == nil || !result.Status.Terminal() {
		return nil
	}
	// The Host's clock does not order its runs after the ones still to come.
	now := time.Now().UTC()
	completed := now
	if result.CompletedAt != nil && result.CompletedAt.Before(now) {
		completed = result.CompletedAt.UTC()
	}
	stored, err := a.catalogs.RecordConfigLocalRun(ctx, &resource.ConfigLocalRun{AgentID: result.AgentID, OperationID: result.OperationID,
		CatalogID: result.CatalogID, CatalogRevision: result.CatalogRevision, Status: string(result.Status), Code: result.Code,
		Items: localItems(result.Output), DroppedResults: result.DroppedResults, CatalogSuspended: result.CatalogSuspended,
		CompletedAt: completed, ReceivedAt: now})
	if err != nil {
		return fmt.Errorf("store local run: %w", err)
	}
	if stored && result.CatalogSuspended {
		a.sink.Logger.Warn("agent stopped re-applying a catalog", "agent_id", result.AgentID, "catalog_id", result.CatalogID,
			"catalog_revision", result.CatalogRevision)
	}
	return nil
}

// localItems keeps the ID, status and error class of each item of an output.
// The Host is not trusted and nothing else of it is kept.
func localItems(output []byte) []resource.ConfigLocalItem {
	var decoded configv1.TaskOutput
	if json.Unmarshal(output, &decoded) != nil {
		return nil
	}
	var items []resource.ConfigLocalItem
	for _, item := range decoded.Items {
		if len(items) == maxLocalItems {
			break
		}
		if !agentv1.ValidIdentifier(item.ID) || !agentv1.ValidIdentifier(string(item.Status)) {
			continue
		}
		kept := resource.ConfigLocalItem{ID: item.ID, Status: string(item.Status)}
		if item.Error != nil && agentv1.ValidIdentifier(string(item.Error.Class)) {
			kept.ErrorClass = string(item.Error.Class)
		}
		items = append(items, kept)
	}
	return items
}
