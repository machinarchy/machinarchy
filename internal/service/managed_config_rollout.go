package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Advancing a rollout (ADR-085 §2–§5). Each step records the results of
// released Hosts and then does at most one thing: abort, complete, pause,
// move the health gate on or release the next batch. It writes once, against the version it read, so a
// restart or a second replica cannot release a batch twice. Whatever cannot be
// verified before a release stops it.

// rolloutSource is the actor of the audit events of automatic steps.
const rolloutSource = "rollout-controller"

// Error classes of a rollout Host that has no target result of its own.
const (
	rolloutOperationMissing = "operation_missing"
	rolloutNotMatched       = "not_matched"
	rolloutConflict         = "item_conflict"
	rolloutHostChanged      = "host_changed"
)

// RolloutSource finds the rollouts to advance.
type RolloutSource interface {
	ListActiveConfigRolloutKeys(ctx context.Context, after resource.ConfigRolloutKey, limit int) ([]resource.ConfigRolloutKey, error)
}

// RolloutSource finds the rollouts this service can advance.
func (s *ConfigRolloutService) RolloutSource() (RolloutSource, error) {
	if s.rollouts == nil || s.configurations == nil || s.identities == nil {
		return nil, errors.New("this service cannot advance config rollouts")
	}
	return s.rollouts, nil
}

// StepConfigRollout advances one rollout as far as it can go now and returns it
// as stored, with changed true if this call wrote it. It returns nil for a
// rollout that is gone or that someone else wrote first.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *ConfigRolloutService) StepConfigRollout(ctx context.Context, workspaceID domain.WorkspaceID, id resource.ID, now time.Time) (*resource.ConfigRollout, bool, error) {
	if _, err := s.RolloutSource(); err != nil {
		return nil, false, err
	}
	rollout, err := s.rollouts.GetConfigRollout(ctx, workspaceID, id)
	if errors.Is(err, resource.ErrConfigRolloutNotFound) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	changed, finished, err := s.recordRolloutResults(ctx, rollout)
	if err != nil {
		return nil, false, err
	}
	var operations []*resource.Operation
	var decision *resource.ConfigPolicyDecision
	var assignmentVersion uint64
	if !rollout.State.Final() {
		assignment, err := s.configurations.GetConfigAssignment(ctx, workspaceID, string(rollout.AssignmentID))
		if errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			return nil, false, nil // its rollouts went with it
		}
		if err != nil {
			return nil, false, err
		}
		plan, err := s.configurations.GetConfigPlan(ctx, workspaceID, rollout.PlanID)
		if err != nil {
			return nil, false, err
		}
		last := rollout.LastBatch()
		to := func(state resource.ConfigRolloutState, reason string) {
			rollout.State, rollout.Reason, changed = state, reason, true
		}
		switch {
		case assignment.ResourceVersion != plan.AssignmentVersion:
			to(resource.RolloutAborted, "the assignment changed since the plan")
		case rollout.CanaryFailures() > 0:
			to(resource.RolloutAborted, canaryReason(rollout))
		case rollout.ReleasedBatch == last && finished:
			to(resource.RolloutCompleted, "")
		case !now.Before(rollout.ExpiresAt):
			to(resource.RolloutAborted, "the rollout is older than its lifetime; plan again")
		case rollout.State == resource.RolloutPendingApproval:
			if approval, _ := rollout.WaitingApproval(); approval == nil || !now.Before(approval.ExpiresAt) {
				to(resource.RolloutAborted, "nobody approved the rollout in time")
			}
		case rollout.State != resource.RolloutRunning || rollout.ReleasedBatch == last:
		case rollout.Failures >= rollout.FailureThreshold:
			to(resource.RolloutPaused, thresholdReason(rollout))
		case finished && rollout.AwaitsGate():
			var reason string
			var moved bool
			operations, reason, moved, err = s.stepGate(ctx, rollout, assignment, plan, now)
			if err != nil {
				return nil, false, err
			}
			changed = changed || moved
			if reason != "" {
				to(resource.RolloutPaused, reason)
			}
		case finished && rollout.NeedsSecondApproval():
			if err := rollout.RequireSecondApproval(now.Add(s.rules.approvalTTL())); err != nil {
				return nil, false, err
			}
			changed = true
		case finished:
			var reason string
			operations, decision, reason, err = s.releaseBatch(ctx, rollout, assignment, plan, now)
			if err != nil {
				return nil, false, err
			}
			changed = true
			switch {
			case reason != "":
				to(resource.RolloutPaused, reason)
			case rollout.CanaryFailures() > 0:
				// A canary Host was refused at release.
				to(resource.RolloutAborted, canaryReason(rollout))
			case rollout.Failures >= rollout.FailureThreshold && rollout.ReleasedBatch < last:
				// Hosts refused at release reached the threshold.
				to(resource.RolloutPaused, thresholdReason(rollout))
			}
		}
		assignmentVersion = plan.AssignmentVersion
	}
	if !changed {
		return rollout, false, nil
	}
	rollout.UpdatedAt = now.UTC()
	err = s.rollouts.CommitConfigRollout(domain.WithAuditActor(ctx, domain.AuditActor{Source: rolloutSource}), rollout, assignmentVersion, operations, decision)
	if errors.Is(err, resource.ErrConflict) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return rollout, true, nil
}

func canaryReason(rollout *resource.ConfigRollout) string {
	return fmt.Sprintf("%d canary Host(s) failed; plan again", rollout.CanaryFailures())
}

func thresholdReason(rollout *resource.ConfigRollout) string {
	return fmt.Sprintf("%d Host(s) failed, reaching the failure threshold of %d", rollout.Failures, rollout.FailureThreshold)
}

// recordRolloutResults takes over the final target states of the released
// Operations. finished is true when every one of them has ended and every
// released Host has its result.
func (s *ConfigRolloutService) recordRolloutResults(ctx context.Context, rollout *resource.ConfigRollout) (changed, finished bool, err error) {
	finished = true
	operations := map[resource.ID]*resource.Operation{}
	for i := range rollout.Hosts {
		host := rollout.Hosts[i]
		// Operations of earlier batches ended before the next was released.
		if host.OperationID == "" || (host.State != resource.RolloutHostReleased && host.Batch != rollout.ReleasedBatch) {
			continue
		}
		op, read := operations[host.OperationID]
		if !read {
			op, err = s.operations.GetOperation(ctx, rollout.WorkspaceID, host.OperationID)
			if err != nil && !errors.Is(err, resource.ErrOperationNotFound) {
				return false, false, err
			}
			operations[host.OperationID] = op
		}
		if op != nil && !op.IsTerminal() {
			finished = false
		}
		if host.State != resource.RolloutHostReleased {
			continue
		}
		if op == nil {
			rollout.Fail(i, rolloutOperationMissing)
			changed = true
			continue
		}
		j := slices.IndexFunc(op.Status.Targets, func(t resource.OperationTarget) bool { return t.Spec.HostID == host.Target.HostID })
		switch {
		case j >= 0 && op.Status.Targets[j].State == resource.TargetSucceeded:
			rollout.Hosts[i].State = resource.RolloutHostSucceeded
		case j >= 0 && resource.TargetProgress(op.Status.Targets[j].State) == 2:
			class := string(op.Status.Targets[j].State)
			if result := op.Status.Targets[j].Result; result != nil && result.ErrorClass != "" {
				class = string(result.ErrorClass)
			}
			rollout.Fail(i, class)
		case op.IsTerminal():
			// An Operation that ended without an answer for the Host.
			rollout.Fail(i, string(op.Status.State))
		default:
			finished = false
			continue
		}
		changed = true
	}
	return changed, finished, nil
}

// rolloutRun is what must hold for a rollout to send anything.
type rolloutRun struct {
	principal domain.Principal
	parsed    *resource.ParsedConfiguration
	matched   *resource.HostTargetSet
}

// checkRolloutRun makes the checks that come before a release and before a
// health gate. A reason says why the rollout must pause.
func (s *ConfigRolloutService) checkRolloutRun(ctx context.Context, rollout *resource.ConfigRollout, assignment *resource.ConfigAssignment,
	plan *resource.ConfigPlan, now time.Time) (*rolloutRun, string, error) {
	principal, reason, err := s.actors.storedPrincipal(ctx, rollout.Actor.UserID, rollout.Actor.APITokenID, rollout.WorkspaceID, now)
	if err != nil {
		return nil, "", err
	}
	if reason != "" {
		return nil, "whoever started or last resumed the rollout can no longer run it: " + reason, nil
	}
	if reason, err := s.rolloutApprovalReason(ctx, rollout); err != nil || reason != "" {
		return nil, reason, err
	}
	parsed, err := s.reader.parsedRevision(ctx, rollout.WorkspaceID, assignment)
	if err != nil {
		return nil, "", err
	}
	if parsed.SHA256 != plan.DocumentSHA256 {
		return nil, "the revision is not the planned one", nil
	}
	set, err := s.targets.resolveTargets(ctx, rollout.WorkspaceID, assignment.Targets)
	if errors.Is(err, resource.ErrHostGroupNotFound) {
		return nil, "a group of the assignment's target rule is gone", nil
	}
	if err != nil {
		return nil, "", err
	}
	if len(set.Matched) > assignment.MaxTargets {
		return nil, fmt.Sprintf("the rule matches %d hosts, more than maxTargets %d", len(set.Matched), assignment.MaxTargets), nil
	}
	matchedIDs := make([]resource.ID, len(set.Matched))
	for i := range set.Matched {
		matchedIDs[i] = set.Matched[i].Metadata.ID
	}
	if missing, err := s.actors.storedMissing(ctx, principal, matchedIDs, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil || missing != "" {
		if missing != "" {
			missing = "whoever started or last resumed the rollout can no longer run it: " + missing
		}
		return nil, missing, err
	}
	return &rolloutRun{principal: principal, parsed: parsed, matched: set}, "", nil
}

// rolloutTarget reads a planned Host as it is now. A class says the Host is no
// longer as planned and may be sent nothing; a reason, that the rollout must
// pause. ctx carries the confirmed environments.
func (s *operationBuilder) rolloutTarget(ctx context.Context, workspaceID domain.WorkspaceID,
	then resource.OperationTargetSpec) (now resource.OperationTargetSpec, class, reason string, err error) {
	current, err := s.operationTargets(ctx, workspaceID, []resource.ID{then.HostID}, resource.ConnectorAgent, resource.ConnectorSSH)
	var protected *domain.ProtectedEnvironmentError
	switch {
	case errors.As(err, &protected):
		return now, "", "a Host is in a protected environment the rollout does not confirm", nil
	case errors.Is(err, resource.ErrHostNotFound), errors.Is(err, resource.ErrAccessProfileNotFound),
		errors.Is(err, resource.ErrInvalidResource), errors.Is(err, domain.ErrInvalidInput):
		return now, rolloutHostChanged, "", nil
	case err != nil:
		return now, "", "", err
	}
	if current[0].HostGeneration != then.HostGeneration || current[0].AccessProfileID != then.AccessProfileID ||
		current[0].AccessProfileRevision != then.AccessProfileRevision {
		return now, rolloutHostChanged, "", nil
	}
	return current[0], "", "", nil
}

// releaseBatch builds the Operations of the next batch and marks its Hosts. A
// reason instead says why the rollout must pause; rollout is then unchanged. A
// Host that is no longer as planned is sent nothing and counts as failed. If it
// is a canary Host, nothing is sent to any Host and no batch is released. An
// enforcing Config Policy that blocks a Host to be sent pauses the rollout;
// otherwise the decision to store with the release is returned, if any.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *ConfigRolloutService) releaseBatch(ctx context.Context, rollout *resource.ConfigRollout, assignment *resource.ConfigAssignment,
	plan *resource.ConfigPlan, now time.Time) ([]*resource.Operation, *resource.ConfigPolicyDecision, string, error) {
	run, reason, err := s.checkRolloutRun(ctx, rollout, assignment, plan, now)
	if err != nil || reason != "" {
		return nil, nil, reason, err
	}
	principal, parsed, set := run.principal, run.parsed, run.matched
	batch := rollout.ReleasedBatch + 1
	var ids []resource.ID
	for _, host := range rollout.Hosts {
		if host.Batch == batch {
			ids = append(ids, host.Target.HostID)
		}
	}
	if assignment.ExceedsBatchLimit(len(ids)) {
		return nil, nil, fmt.Sprintf("batch %d has %d hosts, more than the assignment's maxBatchSize %d", batch, len(ids), assignment.MaxBatchSize), nil
	}
	conflicts, err := s.planService.planConflicts(ctx, assignment, parsed, ids)
	if err != nil {
		return nil, nil, "", err
	}
	ctx = domain.WithConfirmedEnvironments(ctx, rollout.ConfirmedEnvironments)
	var targets []resource.OperationTargetSpec
	changes := map[resource.ID][]plannedChange{}
	refused := map[int]string{}
	for i, host := range rollout.Hosts {
		if host.Batch != batch {
			continue
		}
		id := host.Target.HostID
		if !slices.ContainsFunc(set.Matched, func(h resource.Host) bool { return h.Metadata.ID == id }) {
			refused[i] = rolloutNotMatched
			continue
		}
		if slices.ContainsFunc(conflicts[id], func(c resource.ConfigPlanConflict) bool {
			return slices.ContainsFunc(host.Items, func(item resource.ConfigRolloutItem) bool { return item.ID == c.ItemID })
		}) {
			refused[i] = rolloutConflict
			continue
		}
		current, class, reason, err := s.builder.rolloutTarget(ctx, rollout.WorkspaceID, host.Target)
		switch {
		case err != nil || reason != "":
			return nil, nil, reason, err
		case class != "":
			refused[i] = class
			continue
		}
		targets = append(targets, current)
		for _, item := range host.Items {
			changes[id] = append(changes[id], plannedChange{itemID: item.ID, fingerprint: item.Fingerprint})
		}
	}
	if batch == 1 && rollout.CanarySize > 0 && len(refused) > 0 {
		for i, class := range refused {
			rollout.Fail(i, class)
		}
		return nil, nil, "", nil
	}
	var operations []*resource.Operation
	var decision *resource.ConfigPolicyDecision
	if len(targets) > 0 {
		ids := make([]resource.ID, len(targets))
		for i, target := range targets {
			ids[i] = target.HostID
		}
		decision, err = s.gate.enforceConfigPolicies(domain.WithAuditActor(ctx, domain.AuditActor{Source: rolloutSource}),
			resource.ConfigPolicyPathRolloutBatch, principal, plan, assignment, parsed, ids)
		if errors.Is(err, resource.ErrConfigPolicyBlocked) {
			return nil, nil, err.Error(), nil
		}
		if err != nil {
			return nil, nil, "", err
		}
		// The rollout's approval, or the policy asking for none, covers each batch.
		if operations, err = s.applyService.newApplyOperations(ctx, principal, plan, parsed, targets, changes, true); err != nil {
			return nil, nil, "", err
		}
	}
	for _, op := range operations {
		op.OwnerKind, op.OwnerID = resource.RolloutOwnerKind, rollout.ID
		for _, target := range op.Spec.Targets {
			i := slices.IndexFunc(rollout.Hosts, func(h resource.ConfigRolloutHost) bool { return h.Target.HostID == target.HostID })
			rollout.Hosts[i].State, rollout.Hosts[i].OperationID = resource.RolloutHostReleased, op.ID
		}
	}
	for i := range rollout.Hosts {
		if class := refused[i]; class != "" {
			rollout.Fail(i, class)
		}
	}
	rollout.ReleasedBatch = batch
	return operations, decision, "", nil
}

// rolloutApprovalReason says why the rollout's approval, or the lack of one, no
// longer allows a release (ADR-085 §5, ADR-087 §3).
func (s *ConfigRolloutService) rolloutApprovalReason(ctx context.Context, rollout *resource.ConfigRollout) (string, error) {
	approval := rollout.CoveringApproval()
	if approval == nil && !rollout.TwoStages {
		if (resource.TaskSpec{Name: agentv1.TaskConfigApply}).NeedsApproval(s.rules.approval, len(rollout.Hosts)) {
			return "the policy now requires approval and the rollout has none", nil
		}
		return "", nil
	}
	if approval == nil || approval.Decision != resource.ApprovalApproved {
		return "the rollout is not approved", nil
	}
	role, err := s.identities.GetWorkspaceRole(ctx, approval.DecidedByUserID, rollout.WorkspaceID)
	if errors.Is(err, domain.ErrMembershipNotFound) || err == nil && !role.Allows(domain.PermissionRunsApprove) {
		return "whoever approved the rollout can no longer approve", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the approver's membership: %w", err)
	}
	return "", nil
}
