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

// What people do with a rollout (ADR-085 §4, §5). Nothing here releases a
// batch: that is StepConfigRollout.

var errNoRollouts = errors.New("this service has no config rollouts")

// ConfigRolloutView is a rollout with its results per batch and per Host.
type ConfigRolloutView struct {
	ID           resource.ID                 `json:"id"`
	AssignmentID resource.ID                 `json:"assignmentId"`
	PlanID       resource.ID                 `json:"planId"`
	State        resource.ConfigRolloutState `json:"state" swaggertype:"string" enums:"pending_approval,running,paused,completed,aborted"`
	// Reason says why the rollout is paused or aborted, or waits for a second
	// approval.
	Reason           string `json:"reason,omitempty"`
	BatchSize        int    `json:"batchSize"`
	FailureThreshold int    `json:"failureThreshold"`
	// CanarySize is the size of batch 1 when it is a canary.
	CanarySize int `json:"canarySize,omitempty"`
	// HealthGate is set when each batch but the last is checked; the batches
	// show the state of their gate.
	HealthGate    *resource.ConfigRolloutHealthGate `json:"healthGate,omitempty"`
	ReleasedBatch int                               `json:"releasedBatch"`
	// Failures counts since creation or the last resume.
	Failures      int `json:"failures"`
	TotalFailures int `json:"totalFailures"`
	// Actor is whoever started or last resumed the rollout.
	Actor resource.ActorRef `json:"actor"`
	// Approval is the approval of stage 1. With twoStages it covers the canary
	// alone, and secondApproval, set once asked for, covers the other Hosts.
	Approval       *resource.OperationApproval   `json:"approval,omitempty"`
	TwoStages      bool                          `json:"twoStages,omitempty"`
	SecondApproval *resource.OperationApproval   `json:"secondApproval,omitempty"`
	CreatedAt      time.Time                     `json:"createdAt"`
	UpdatedAt      time.Time                     `json:"updatedAt"`
	ExpiresAt      time.Time                     `json:"expiresAt"`
	Batches        []resource.ConfigRolloutBatch `json:"batches"`
	Hosts          []ConfigRolloutHostView       `json:"hosts"`
}

// ConfigRolloutHostView is one Host of a rollout.
type ConfigRolloutHostView struct {
	HostID      resource.ID                     `json:"hostId"`
	Name        string                          `json:"name"`
	Batch       int                             `json:"batch"`
	State       resource.ConfigRolloutHostState `json:"state" swaggertype:"string" enums:"pending,released,succeeded,failed"`
	ErrorClass  string                          `json:"errorClass,omitempty"`
	OperationID resource.ID                     `json:"operationId,omitempty"`
}

func configRolloutView(r *resource.ConfigRollout) *ConfigRolloutView {
	view := &ConfigRolloutView{ID: r.ID, AssignmentID: r.AssignmentID, PlanID: r.PlanID, State: r.State, Reason: r.Reason,
		BatchSize: r.BatchSize, FailureThreshold: r.FailureThreshold, CanarySize: r.CanarySize, HealthGate: r.HealthGate, ReleasedBatch: r.ReleasedBatch, Failures: r.Failures,
		TotalFailures: r.TotalFailures, Actor: r.Actor, Approval: r.Approval, TwoStages: r.TwoStages, SecondApproval: r.SecondApproval, CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
		ExpiresAt: r.ExpiresAt, Batches: r.Batches(), Hosts: make([]ConfigRolloutHostView, len(r.Hosts))}
	for i, host := range r.Hosts {
		view.Hosts[i] = ConfigRolloutHostView{HostID: host.Target.HostID, Name: host.Target.DisplayName, Batch: host.Batch,
			State: host.State, ErrorClass: host.ErrorClass, OperationID: host.OperationID}
	}
	return view
}

// StartConfigRollout stores a rollout of a complete plan. It checks what an
// apply checks, for every Host, and sends nothing: the Control Manager releases
// the batches. The answer is the apply, with no Hosts released yet.
func (s *ConfigRolloutService) StartConfigRollout(ctx context.Context, principal domain.Principal, planID resource.ID, hash string,
	settings resource.ConfigRolloutSettings) (*ConfigApplyView, error) {
	reviewed, err := s.applyService.reviewedPlan(ctx, principal, planID, hash)
	if err != nil {
		return nil, err
	}
	if s.rollouts == nil {
		return nil, errNoRollouts
	}
	if len(reviewed.changes) == 0 {
		return nil, notApplicable("it found nothing to change")
	}
	if _, err := s.applyService.applyTargets(ctx, reviewed.assignment, reviewed.parsed, reviewed.plan, reviewed.changes); err != nil {
		return nil, err
	}
	changes := make(map[resource.ID][]resource.ConfigRolloutItem, len(reviewed.changes))
	for id, planned := range reviewed.changes {
		for _, change := range planned {
			changes[id] = append(changes[id], resource.ConfigRolloutItem{ID: change.itemID, Fingerprint: change.fingerprint})
		}
	}
	now := s.rules.now()
	actor := resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
	rollout, err := resource.NewConfigRollout(reviewed.assignment, reviewed.plan, changes, settings, actor, domain.ConfirmedEnvironments(ctx), now)
	if err != nil {
		return nil, err
	}
	ids := make([]resource.ID, len(rollout.Hosts))
	for i, host := range rollout.Hosts {
		ids[i] = host.Target.HostID
	}
	// Refuses only: an allowed decision is stored with the batch it releases.
	if _, err := s.gate.enforceConfigPolicies(ctx, resource.ConfigPolicyPathRolloutStart, principal, reviewed.plan,
		reviewed.assignment, reviewed.parsed, ids); err != nil {
		return nil, err
	}
	// The policy counts the Hosts of the whole rollout, so batches never avoid
	// approval.
	if (resource.TaskSpec{Name: agentv1.TaskConfigApply}).NeedsApproval(s.rules.approval, len(rollout.Hosts)) {
		if err := rollout.RequireApproval(now.Add(s.rules.approvalTTL())); err != nil {
			return nil, err
		}
	}
	if err := s.rollouts.CreateConfigRollout(ctx, reviewed.plan, rollout); err != nil {
		return nil, err
	}
	return &ConfigApplyView{PlanID: rollout.PlanID, RolloutID: rollout.ID, AssignmentID: rollout.AssignmentID, Revision: reviewed.plan.Revision,
		CreatedAt: rollout.CreatedAt, CreatedBy: actor, State: ConfigApplyPending, Hosts: []ConfigApplyHostView{}}, nil
}

// GetConfigRollout reads a rollout.
func (s *ConfigRolloutService) GetConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*ConfigRolloutView, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.rollouts == nil {
		return nil, errNoRollouts
	}
	rollout, err := s.rollouts.GetConfigRollout(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	return configRolloutView(rollout), nil
}

// ListConfigRollouts returns one page of the workspace's rollouts, newest
// first. It needs what reading one rollout needs.
func (s *ConfigRolloutService) ListConfigRollouts(ctx context.Context, principal domain.Principal, filter resource.ConfigRolloutListFilter) (*resource.Page[resource.ConfigRolloutSummary], error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	if s.rollouts == nil {
		return nil, errNoRollouts
	}
	if filter.State != "" && !filter.State.Valid() {
		return nil, fmt.Errorf("%w: unknown rollout state", resource.ErrInvalidResource)
	}
	filter.WorkspaceID = principal.WorkspaceID
	filter.Limit = resource.PageLimit(filter.Limit)
	summaries, err := s.rollouts.ListConfigRollouts(ctx, filter)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.ConfigRolloutSummary]{Items: summaries}
	if len(summaries) == filter.Limit {
		page.NextCursor = summaries[len(summaries)-1].Cursor
	}
	return page, nil
}

func rolloutRefused(format string, args ...any) error {
	return fmt.Errorf("%w: %s", resource.ErrConfigRolloutRefused, fmt.Sprintf(format, args...))
}

// PauseConfigRollout stops a running rollout from releasing further batches.
// Operations already released go on.
func (s *ConfigRolloutService) PauseConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*ConfigRolloutView, error) {
	return s.changeRollout(ctx, principal, id, domain.PermissionRunsExecute, func(r *resource.ConfigRollout, _ time.Time) error {
		if r.State != resource.RolloutRunning {
			return rolloutRefused("it is %s, not running", r.State)
		}
		r.State, r.Reason = resource.RolloutPaused, "paused on request"
		return nil
	})
}

// AbortConfigRollout ends a rollout, also one that waits for approval.
// Operations already released are not cancelled.
func (s *ConfigRolloutService) AbortConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*ConfigRolloutView, error) {
	return s.changeRollout(ctx, principal, id, domain.PermissionRunsExecute, func(r *resource.ConfigRollout, _ time.Time) error {
		if r.State.Final() {
			return rolloutRefused("it is already %s", r.State)
		}
		r.State, r.Reason = resource.RolloutAborted, "aborted on request"
		return nil
	})
}

// ResumeConfigRollout lets a paused rollout release again, with a new failure
// count and a new health gate, acting for the caller from now on. The caller confirms the protected
// environments of the Hosts still to be released or checked, and the approval, or the lack
// of one, must still hold.
func (s *ConfigRolloutService) ResumeConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID) (*ConfigRolloutView, error) {
	return s.changeRollout(ctx, principal, id, domain.PermissionRunsExecute, func(r *resource.ConfigRollout, now time.Time) error {
		if r.State != resource.RolloutPaused {
			return rolloutRefused("it is %s, not paused", r.State)
		}
		if err := s.rolloutStillCurrent(ctx, r, now); err != nil {
			return err
		}
		if s.identities == nil {
			return errNoRollouts
		}
		reason, err := s.rolloutApprovalReason(ctx, r)
		if err != nil {
			return err
		}
		if reason != "" {
			return rolloutRefused("%s; abort it and plan again", reason)
		}
		if err := s.guardPendingHosts(ctx, r); err != nil {
			return err
		}
		if err := s.gate.enforceRolloutPolicies(ctx, resource.ConfigPolicyPathRolloutResume, principal, r); err != nil {
			return err
		}
		r.State, r.Reason, r.Failures = resource.RolloutRunning, "", 0
		// Whatever the gate had found, it checks again (ADR-086 §4).
		r.DropGate(r.ReleasedBatch)
		r.Actor = resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
		r.ConfirmedEnvironments = slices.Clone(domain.ConfirmedEnvironments(ctx))
		return nil
	})
}

// ApproveConfigRollout accepts the stage a rollout waits for. As for a run, it
// needs runs:approve and someone other than whoever started it, or the only owner
// with a fresh code. The caller
// names the stage, so that a decision about the canary never covers the other
// Hosts (ADR-087 §4).
func (s *ConfigRolloutService) ApproveConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID, stage int) (*ConfigRolloutView, error) {
	spent := false
	return s.changeRollout(ctx, principal, id, domain.PermissionRunsApprove, func(r *resource.ConfigRollout, now time.Time) error {
		approval, err := waitingRolloutApproval(r, stage, now)
		if err != nil {
			return err
		}
		note, err := s.approvers.mayRelease(ctx, principal, now, resource.ErrSelfApproval, r.CreatedByUserID, r.Actor.UserID)
		if err != nil {
			return err
		}
		if err := s.rolloutStillCurrent(ctx, r, now); err != nil {
			return err
		}
		if err := s.gate.enforceRolloutPolicies(ctx, resource.ConfigPolicyPathRolloutApproval, principal, r); err != nil {
			return err
		}
		if err := s.approvers.spendConfirmation(ctx, principal, note, &spent); err != nil {
			return err
		}
		approval.Release(principal.UserID, now, note)
		r.State, r.Reason = resource.RolloutRunning, ""
		return nil
	})
}

// RejectConfigRollout ends a rollout that waits for approval. At stage 1
// nothing was sent; at stage 2 the canary Hosts stay changed.
func (s *ConfigRolloutService) RejectConfigRollout(ctx context.Context, principal domain.Principal, id resource.ID, stage int) (*ConfigRolloutView, error) {
	return s.changeRollout(ctx, principal, id, domain.PermissionRunsApprove, func(r *resource.ConfigRollout, now time.Time) error {
		approval, err := waitingRolloutApproval(r, stage, now)
		if err != nil {
			return err
		}
		if principal.UserID == r.Actor.UserID || principal.UserID == r.CreatedByUserID {
			return resource.ErrSelfApproval
		}
		approval.Decision, approval.DecidedByUserID, approval.DecidedAt = resource.ApprovalRejected, principal.UserID, &now
		r.State, r.Reason = resource.RolloutAborted, "the rollout was rejected"
		return nil
	})
}

// waitingRolloutApproval returns what the rollout waits for, when it is stage.
// Neither whoever started the rollout nor whoever last resumed it may decide it,
// except the only owner, who may confirm it.
func waitingRolloutApproval(r *resource.ConfigRollout, stage int, now time.Time) (*resource.OperationApproval, error) {
	approval, waiting := r.WaitingApproval()
	if approval == nil {
		return nil, resource.ErrNotPendingApproval
	}
	if stage != waiting {
		return nil, rolloutRefused("it waits for approval of stage %d, not %d", waiting, stage)
	}
	if !now.Before(approval.ExpiresAt) {
		return nil, resource.ErrApprovalExpired
	}
	return approval, nil
}

// rolloutStillCurrent refuses to let a rollout run that the controller would
// abort.
func (s *ConfigRolloutService) rolloutStillCurrent(ctx context.Context, r *resource.ConfigRollout, now time.Time) error {
	if !now.Before(r.ExpiresAt) {
		return rolloutRefused("it is older than its lifetime; plan again")
	}
	plan, err := s.configurations.GetConfigPlan(ctx, r.WorkspaceID, r.PlanID)
	if err != nil {
		return err
	}
	_, err = s.reader.plannedAssignment(ctx, plan)
	return err
}

// guardPendingHosts requires the confirmation of the protected environments the
// unreleased Hosts, and those a health gate has yet to check, are in now. A Host
// that is gone is left to the release or the gate.
func (s *ConfigRolloutService) guardPendingHosts(ctx context.Context, r *resource.ConfigRollout) error {
	var environments []int
	for _, host := range r.Hosts {
		checked := r.AwaitsGate() && host.Batch == r.ReleasedBatch && host.State == resource.RolloutHostSucceeded
		if host.State != resource.RolloutHostPending && !checked {
			continue
		}
		current, err := s.hosts.GetHost(ctx, r.WorkspaceID, host.Target.HostID)
		if errors.Is(err, resource.ErrHostNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		environments = append(environments, current.Metadata.EnvironmentID)
	}
	return s.scope.guardEnvironments(ctx, r.WorkspaceID, environments...)
}

// changeRollout authorizes, then writes what change did against the version it
// read, trying again when the controller wrote in between.
func (s *ConfigRolloutService) changeRollout(ctx context.Context, principal domain.Principal, id resource.ID, permission domain.Permission,
	change func(*resource.ConfigRollout, time.Time) error) (*ConfigRolloutView, error) {
	// Approving stays with the workspace role; running is checked by the Hosts.
	authorize := s.reader.authorizeConfigurations
	if permission == domain.PermissionRunsExecute {
		authorize = s.reader.authorizeConfigurationWork
	}
	if err := authorize(principal, permission); err != nil {
		return nil, err
	}
	if s.rollouts == nil {
		return nil, errNoRollouts
	}
	var err error
	for range 5 {
		var rollout *resource.ConfigRollout
		if rollout, err = s.rollouts.GetConfigRollout(ctx, principal.WorkspaceID, id); err != nil {
			return nil, err
		}
		ids := make([]resource.ID, len(rollout.Hosts))
		for i := range rollout.Hosts {
			ids[i] = rollout.Hosts[i].Target.HostID
		}
		if err := requireOnHosts(ctx, s.scope.environments, s.scope.hosts, principal, permission, ids); err != nil {
			return nil, err
		}
		now := s.rules.now()
		if err = change(rollout, now); err != nil {
			return nil, err
		}
		rollout.UpdatedAt = now
		// No batch is released here, so no assignment version is needed.
		if err = s.rollouts.CommitConfigRollout(ctx, rollout, 0, nil); err == nil {
			return configRolloutView(rollout), nil
		}
		if !errors.Is(err, resource.ErrConflict) {
			return nil, err
		}
	}
	return nil, err
}
