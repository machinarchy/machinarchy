package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// The health gate after a batch (ADR-086 §3–§5): wait, observe every item on
// the Hosts that succeeded, and pass only if all answer compliant. Anything
// else, including no answer, pauses the rollout. Each move is written by the
// step that made it, against the version it read.

// Error classes of a gate failure that has no target result of its own.
const (
	rolloutNotCompliant = "not_compliant"
	rolloutNoResult     = "no_result"
)

// stepGate moves the gate of the last released batch on. It returns the
// Operations of a check that starts, a reason when the rollout must pause, and
// whether the gate changed.
func (s *ConfigRolloutService) stepGate(ctx context.Context, rollout *resource.ConfigRollout, assignment *resource.ConfigAssignment,
	plan *resource.ConfigPlan, now time.Time) ([]*resource.Operation, string, bool, error) {
	batch := rollout.ReleasedBatch
	gate := rollout.Gate(batch)
	if gate == nil {
		delay := time.Duration(*rollout.HealthGate.DelaySeconds) * time.Second
		rollout.Gates = append(rollout.Gates, resource.ConfigRolloutGate{Batch: batch, State: resource.RolloutGateWaiting, CheckAt: now.Add(delay).UTC()})
		return nil, "", true, nil
	}
	switch gate.State { //nolint:exhaustive // a decided gate needs no work
	case resource.RolloutGateWaiting:
		if now.Before(gate.CheckAt) {
			return nil, "", false, nil
		}
		operations, reason, err := s.startGate(ctx, rollout, gate, assignment, plan, now)
		if err != nil {
			return nil, "", false, err
		}
		if reason == "" && gate.State == resource.RolloutGateFailed {
			reason = gateReason(gate)
		}
		return operations, reason, reason != "" || len(operations) > 0, nil
	case resource.RolloutGateChecking:
		failed, done, err := s.readGate(ctx, rollout, gate, now)
		if err != nil || !done {
			return nil, "", false, err
		}
		if len(failed) == 0 {
			gate.State = resource.RolloutGatePassed
			return nil, "", true, nil
		}
		gate.State, gate.FailedHosts = resource.RolloutGateFailed, failed
		return nil, gateReason(gate), true, nil
	}
	return nil, gateReason(gate), true, nil
}

func gateReason(gate *resource.ConfigRolloutGate) string {
	if len(gate.FailedHosts) == 0 {
		return fmt.Sprintf("the health gate after batch %d failed: no Host of it succeeded", gate.Batch)
	}
	return fmt.Sprintf("the health gate after batch %d failed for %d Host(s); resume to check again or abort", gate.Batch, len(gate.FailedHosts))
}

// startGate makes the checks of a release and then builds the config.observe
// Operations of the gate, one for each distinct set of items. If a Host cannot
// be checked, or none succeeded, the gate fails and nothing is sent. A reason
// says why the rollout must pause with the gate still waiting.
func (s *ConfigRolloutService) startGate(ctx context.Context, rollout *resource.ConfigRollout, gate *resource.ConfigRolloutGate,
	assignment *resource.ConfigAssignment, plan *resource.ConfigPlan, now time.Time) ([]*resource.Operation, string, error) {
	run, reason, err := s.checkRolloutRun(ctx, rollout, assignment, plan, now)
	if err != nil || reason != "" {
		return nil, reason, err
	}
	var hosts []resource.ConfigRolloutHost
	var ids []resource.ID
	for _, host := range rollout.Hosts {
		if host.Batch == gate.Batch && host.State == resource.RolloutHostSucceeded {
			hosts = append(hosts, host)
			ids = append(ids, host.Target.HostID)
		}
	}
	if len(hosts) == 0 {
		gate.State = resource.RolloutGateFailed
		return nil, "", nil
	}
	conflicts, err := s.planService.planConflicts(ctx, assignment, run.parsed, ids)
	if err != nil {
		return nil, "", err
	}
	ctx = domain.WithConfirmedEnvironments(ctx, rollout.ConfirmedEnvironments)
	type group struct {
		items   []configv1.TaskItem
		targets []resource.OperationTargetSpec
	}
	var groups []*group
	byItems := map[string]*group{}
	var failed []resource.ConfigRolloutGateFailure
	for _, host := range hosts {
		id := host.Target.HostID
		fail := func(class string) {
			failed = append(failed, resource.ConfigRolloutGateFailure{HostID: id, ErrorClass: class})
		}
		if !slices.ContainsFunc(run.matched.Matched, func(h resource.Host) bool { return h.Metadata.ID == id }) {
			fail(rolloutNotMatched)
			continue
		}
		target, class, reason, err := s.builder.rolloutTarget(ctx, rollout.WorkspaceID, host.Target)
		if err != nil || reason != "" {
			return nil, reason, err
		}
		if class != "" {
			fail(class)
			continue
		}
		items, signature := observeItems(run.parsed, conflicts[id])
		if len(items) == 0 {
			fail(rolloutConflict)
			continue
		}
		g := byItems[signature]
		if g == nil {
			g = &group{items: items}
			byItems[signature] = g
			groups = append(groups, g)
		}
		g.targets = append(g.targets, target)
	}
	if len(failed) > 0 {
		gate.State, gate.FailedHosts = resource.RolloutGateFailed, failed
		return nil, "", nil
	}
	key, err := s.applyService.planKey(ctx, plan)
	if err != nil {
		return nil, "", err
	}
	actor := resource.ActorRef{UserID: run.principal.UserID, APITokenID: run.principal.APITokenID}
	operations := make([]*resource.Operation, 0, len(groups))
	for _, g := range groups {
		input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: g.items})
		if err != nil {
			return nil, "", fmt.Errorf("encode %s input: %w", agentv1.TaskConfigObserve, err)
		}
		// The rollout's approval covers the check, so it is not held.
		operation, err := resource.NewOperation(rollout.WorkspaceID, actor,
			resource.OperationSpec{Targets: g.targets, Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: input}}, now.UTC())
		if err != nil {
			return nil, "", err
		}
		operation.OwnerKind, operation.OwnerID = resource.RolloutOwnerKind, rollout.ID
		operations = append(operations, operation)
		gate.OperationIDs = append(gate.OperationIDs, operation.ID)
	}
	due := now.Add(resource.ConfigRolloutGateTimeout).UTC()
	gate.State, gate.DueAt = resource.RolloutGateChecking, &due
	return operations, "", nil
}

// readGate reads what the check has found. done is true when every checked Host
// has answered or the results are overdue.
func (s *ConfigRolloutService) readGate(ctx context.Context, rollout *resource.ConfigRollout, gate *resource.ConfigRolloutGate,
	now time.Time) (failed []resource.ConfigRolloutGateFailure, done bool, err error) {
	var operations []*resource.Operation
	for _, id := range gate.OperationIDs {
		op, err := s.operations.GetOperation(ctx, rollout.WorkspaceID, id)
		if errors.Is(err, resource.ErrOperationNotFound) {
			continue
		}
		if err != nil {
			return nil, false, err
		}
		operations = append(operations, op)
	}
	overdue := gate.DueAt == nil || !now.Before(*gate.DueAt)
	for _, host := range rollout.Hosts {
		if host.Batch != gate.Batch || host.State != resource.RolloutHostSucceeded {
			continue
		}
		class := rolloutOperationMissing
		for _, op := range operations {
			j := slices.IndexFunc(op.Status.Targets, func(t resource.OperationTarget) bool { return t.Spec.HostID == host.Target.HostID })
			if j < 0 {
				continue
			}
			switch {
			case resource.TargetProgress(op.Status.Targets[j].State) == 2:
				class = gateTargetClass(op.Spec.Task, op.Status.Targets[j])
			case op.IsTerminal():
				class = string(op.Status.State)
			case overdue:
				class = rolloutNoResult
			default:
				return nil, false, nil
			}
			break
		}
		if class != "" {
			failed = append(failed, resource.ConfigRolloutGateFailure{HostID: host.Target.HostID, ErrorClass: class})
		}
	}
	return failed, true, nil
}

// gateTargetClass says why a finished target does not pass, "" when it does:
// it succeeded and answered every item asked as compliant.
func gateTargetClass(task resource.TaskSpec, target resource.OperationTarget) string {
	if target.State != resource.TargetSucceeded {
		if target.Result != nil && target.Result.ErrorClass != "" {
			return string(target.Result.ErrorClass)
		}
		return string(target.State)
	}
	if target.Result == nil || target.OutputExpired {
		return rolloutNoResult
	}
	input, err := configv1.DecodeTaskInput(task.Input, false)
	if err != nil {
		return string(resource.ErrorClassInvalidResult)
	}
	items, ok := resource.DecodeConfigResults(target.Result.Output, input.Items, false)
	if !ok {
		return string(resource.ErrorClassInvalidResult)
	}
	if slices.ContainsFunc(items, func(item configv1.ItemResult) bool { return item.Status != configv1.StatusCompliant }) {
		return rolloutNotCompliant
	}
	return ""
}
