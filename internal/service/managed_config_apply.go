package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Applies of a plan (ADR-078 §2). An apply is only config.apply Operations: they
// carry the items the plan found drifted, each with its planned fingerprint and
// the plan's key, so a Host that changed since refuses the item with
// stale_plan. Submitting one needs runs:execute and passes the approval policy.

// ApplyConfigPlan creates the Operations that apply a complete plan. hash is the
// plan the caller reviewed. Anything that no longer holds refuses the whole
// apply: it never changes a different set of Hosts or items than was shown.
// Protected environments are confirmed by the caller, as for a run.
func (s *ConfigApplyService) ApplyConfigPlan(ctx context.Context, principal domain.Principal, planID resource.ID, hash string) (*ConfigApplyView, error) {
	reviewed, err := s.reviewedPlan(ctx, principal, planID, hash)
	if err != nil {
		return nil, err
	}
	if reviewed.assignment.ExceedsBatchLimit(len(reviewed.changes)) {
		return nil, fmt.Errorf("%w: it changes %d hosts, more than the assignment's maxBatchSize %d; apply it as a rollout",
			resource.ErrConfigPlanNotApplicable, len(reviewed.changes), reviewed.assignment.MaxBatchSize)
	}
	operations, err := s.prepareApply(ctx, principal, reviewed.plan, reviewed.assignment, reviewed.parsed, reviewed.changes, false)
	if err != nil {
		return nil, err
	}
	decision, err := s.gate.enforceConfigPolicies(ctx, resource.ConfigPolicyPathApply, principal, reviewed.plan,
		reviewed.assignment, reviewed.parsed, targetHosts(operations...))
	if err != nil {
		return nil, err
	}
	if err := s.configurations.CreateConfigApply(ctx, reviewed.plan, operations, decision); err != nil {
		return nil, err
	}
	return configApplyView(reviewed.plan, operations, true)
}

// reviewed is a complete plan the caller named by its hash, with what is needed
// to apply it.
type reviewed struct {
	plan       *resource.ConfigPlan
	assignment *resource.ConfigAssignment
	parsed     *resource.ParsedConfiguration
	view       *ConfigPlanView
	changes    map[resource.ID][]plannedChange
}

// reviewedPlan authorizes an apply and checks that the plan can still be one.
func (s *ConfigApplyService) reviewedPlan(ctx context.Context, principal domain.Principal, planID resource.ID, hash string) (*reviewed, error) {
	if err := s.reader.authorizeConfigurationWork(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead, domain.PermissionRunsExecute); err != nil {
		return nil, err
	}
	plan, err := s.configurations.GetConfigPlan(ctx, principal.WorkspaceID, planID)
	if err != nil {
		return nil, err
	}
	// Before the plan is read: a refusal says nothing about what it found.
	if err := requireOnHosts(ctx, s.reader.scope.environments, s.reader.scope.hosts, principal, domain.PermissionRunsExecute, planHostIDs(plan)); err != nil {
		return nil, err
	}
	view, err := s.reader.configPlanView(ctx, plan, true)
	if err != nil {
		return nil, err
	}
	switch {
	case view.State != ConfigPlanComplete:
		return nil, notApplicable("it is %s, not complete", view.State)
	case hash == "" || hash != view.Hash:
		return nil, notApplicable("the hash is not the hash of this plan")
	}
	assignment, err := s.reader.plannedAssignment(ctx, plan)
	if err != nil {
		return nil, err
	}
	parsed, err := s.reader.parsedRevision(ctx, principal.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	if parsed.SHA256 != plan.DocumentSHA256 {
		return nil, notApplicable("the revision is not the planned one")
	}
	return &reviewed{plan: plan, assignment: assignment, parsed: parsed, view: view, changes: plannedChanges(view)}, nil
}

// prepareApply checks that the Hosts and items still are as planned and builds
// the Operations of an apply of changes, without storing them. standing is true
// where an owner's standing approval of the assignment replaces the approval of
// each Operation (ADR-078 §3).
func (s *ConfigApplyService) prepareApply(ctx context.Context, principal domain.Principal, plan *resource.ConfigPlan,
	assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration, changes map[resource.ID][]plannedChange, standing bool) ([]*resource.Operation, error) {
	if len(changes) == 0 {
		return nil, notApplicable("it found nothing to change")
	}
	targets, err := s.applyTargets(ctx, assignment, parsed, plan, changes)
	if err != nil {
		return nil, err
	}
	return s.newApplyOperations(ctx, principal, plan, parsed, targets, changes, standing)
}

func notApplicable(format string, args ...any) error {
	return fmt.Errorf("%w: %s; plan again", resource.ErrConfigPlanNotApplicable, fmt.Sprintf(format, args...))
}

// plannedAssignment returns the assignment if it is still as planned.
func (s *configReader) plannedAssignment(ctx context.Context, plan *resource.ConfigPlan) (*resource.ConfigAssignment, error) {
	assignment, err := s.configurations.GetConfigAssignment(ctx, plan.WorkspaceID, string(plan.AssignmentID))
	if errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		return nil, notApplicable("the assignment was deleted")
	}
	if err != nil {
		return nil, err
	}
	if assignment.ResourceVersion != plan.AssignmentVersion {
		return nil, notApplicable("the assignment changed since")
	}
	return assignment, nil
}

// checkApplyApproval refuses the approval of a config.apply whose assignment
// changed or was deleted while it waited, whose requester can no longer apply
// it, or that an enforcing Config Policy now blocks. It returns the decision to store with the approval, if any.
func (s *ConfigApplyService) checkApplyApproval(ctx context.Context, principal domain.Principal, op *resource.Operation) (*resource.ConfigPolicyDecision, error) {
	if op.Spec.Task.Name != agentv1.TaskConfigApply {
		return nil, nil
	}
	if s.configurations == nil {
		return nil, errNoConfigurations
	}
	plan, err := s.configurations.GetConfigPlanByApplyOperation(ctx, op.WorkspaceID, op.ID)
	if errors.Is(err, resource.ErrConfigPlanNotFound) {
		return nil, notApplicable("its plan is gone")
	}
	if err != nil {
		return nil, err
	}
	assignment, err := s.reader.plannedAssignment(ctx, plan)
	if err != nil {
		return nil, err
	}
	if err := s.requireRequester(ctx, op); err != nil {
		return nil, err
	}
	parsed, err := s.reader.parsedRevision(ctx, op.WorkspaceID, assignment)
	if err != nil {
		return nil, err
	}
	return s.gate.enforceConfigPolicies(ctx, resource.ConfigPolicyPathApproval, principal, plan, assignment, parsed, targetHosts(op))
}

// requireRequester refuses a held apply whose requester may no longer run
// commands on its Hosts, as a rollout pauses then (ADR-131 §2).
func (s *ConfigApplyService) requireRequester(ctx context.Context, op *resource.Operation) error {
	if s.actors.identities == nil {
		return errors.New("this server cannot check who asked for a config apply")
	}
	requester, reason, err := s.actors.storedPrincipal(ctx, op.CreatedBy.UserID, op.CreatedBy.APITokenID, op.WorkspaceID, s.rules.now())
	if err != nil {
		return err
	}
	if reason == "" {
		reason, err = s.actors.storedMissing(ctx, requester, targetHosts(op), domain.PermissionRunsExecute)
		if err != nil {
			return err
		}
	}
	if reason != "" {
		return notApplicable("whoever asked for it can no longer apply it: %s", reason)
	}
	return nil
}

// targetHosts lists the Hosts the Operations would change.
func targetHosts(operations ...*resource.Operation) []resource.ID {
	var ids []resource.ID
	for _, operation := range operations {
		for _, target := range operation.Spec.Targets {
			ids = append(ids, target.HostID)
		}
	}
	return ids
}

// plannedChange is an item the plan found drifted on a Host.
type plannedChange struct{ itemID, fingerprint string }

// plannedChanges lists, per Host, the drifted items in document order. A Host
// that failed, and an item that was compliant, failed or in conflict, gets
// nothing.
func plannedChanges(view *ConfigPlanView) map[resource.ID][]plannedChange {
	changes := map[resource.ID][]plannedChange{}
	for _, host := range view.Hosts {
		if host.State != ConfigHostObserved {
			continue
		}
		for _, item := range host.Items {
			if item.Status == configv1.StatusDrifted {
				changes[host.HostID] = append(changes[host.HostID], plannedChange{itemID: item.ID, fingerprint: item.Fingerprint})
			}
		}
	}
	return changes
}

// applyTargets checks that every Host to change still matches the rule, is as it
// was observed and has gained no conflict, and snapshots it in plan order.
func (s *ConfigApplyService) applyTargets(ctx context.Context, assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration,
	plan *resource.ConfigPlan, changes map[resource.ID][]plannedChange) ([]resource.OperationTargetSpec, error) {
	set, err := s.targets.resolveTargets(ctx, plan.WorkspaceID, assignment.Targets)
	if err != nil {
		return nil, err
	}
	if len(set.Matched) > assignment.MaxTargets {
		return nil, notApplicable("the rule matches %d hosts, more than maxTargets %d", len(set.Matched), assignment.MaxTargets)
	}
	var ids []resource.ID
	var planned []resource.OperationTargetSpec
	for _, host := range plan.Hosts {
		id := host.Target.HostID
		if changes[id] == nil {
			continue
		}
		if !slices.ContainsFunc(set.Matched, func(h resource.Host) bool { return h.Metadata.ID == id }) {
			return nil, notApplicable("host %s no longer matches the rule", host.Target.DisplayName)
		}
		ids, planned = append(ids, id), append(planned, host.Target)
	}
	conflicts, err := s.planService.planConflicts(ctx, assignment, parsed, ids)
	if err != nil {
		return nil, err
	}
	for _, target := range planned {
		for _, conflict := range conflicts[target.HostID] {
			if slices.ContainsFunc(changes[target.HostID], func(c plannedChange) bool { return c.itemID == conflict.ItemID }) {
				return nil, notApplicable("item %s on host %s is now also managed by assignment %s", conflict.ItemID, target.DisplayName, conflict.AssignmentName)
			}
		}
	}
	targets, err := s.builder.operationTargets(ctx, plan.WorkspaceID, ids, resource.ConnectorAgent, resource.ConnectorSSH)
	if err != nil {
		return nil, err
	}
	for i := range targets {
		now, then := targets[i], planned[i]
		if now.HostGeneration != then.HostGeneration || now.AccessProfileID != then.AccessProfileID || now.AccessProfileRevision != then.AccessProfileRevision {
			return nil, notApplicable("host %s or its access profile changed since", then.DisplayName)
		}
	}
	return targets, nil
}

// newApplyOperations builds one config.apply Operation for each distinct set of
// items and fingerprints, since an Operation has one input for all its targets.
// The approval policy counts the Hosts of the whole apply, so that splitting it
// never avoids approval.
func (s *ConfigApplyService) newApplyOperations(ctx context.Context, principal domain.Principal, plan *resource.ConfigPlan,
	parsed *resource.ParsedConfiguration, targets []resource.OperationTargetSpec, changes map[resource.ID][]plannedChange, standing bool) ([]*resource.Operation, error) {
	key, err := s.planKey(ctx, plan)
	if err != nil {
		return nil, err
	}
	var order []string
	groups := map[string][]resource.OperationTargetSpec{}
	for _, target := range targets {
		var signature strings.Builder
		// Neither an item ID nor a fingerprint holds a slash or an equals sign.
		for _, change := range changes[target.HostID] {
			signature.WriteString(change.itemID + "=" + change.fingerprint + "/")
		}
		if groups[signature.String()] == nil {
			order = append(order, signature.String())
		}
		groups[signature.String()] = append(groups[signature.String()], target)
	}

	now := s.rules.now()
	actor := resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
	operations := make([]*resource.Operation, 0, len(order))
	for _, signature := range order {
		group := groups[signature]
		var items []configv1.TaskItem
		// An item the apply leaves out was compliant at plan time and counts as
		// satisfied, so the input holds only the edges between its items.
		included := map[string]bool{}
		for _, change := range changes[group[0].HostID] {
			included[change.itemID] = true
		}
		for _, change := range changes[group[0].HostID] {
			i := slices.IndexFunc(parsed.Document.Items, func(item configv1.Item) bool { return item.ID == change.itemID })
			if i < 0 {
				return nil, errors.New("a config plan names an item its revision lacks")
			}
			item := parsed.Document.Items[i]
			items = append(items, configv1.TaskItem{ID: item.ID, Type: item.Type, Spec: item.Spec, Fingerprint: change.fingerprint,
				Requires: resource.RequiresAmong(item.Requires, included)})
		}
		input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: items})
		if err != nil {
			return nil, fmt.Errorf("encode %s input: %w", agentv1.TaskConfigApply, err)
		}
		task := resource.TaskSpec{Name: agentv1.TaskConfigApply, Input: input}
		operation, err := resource.NewOperation(plan.WorkspaceID, actor, resource.OperationSpec{Targets: group, Task: task}, now)
		if err != nil {
			return nil, err
		}
		if !standing && operation.Spec.Task.NeedsApproval(s.rules.approval, len(targets)) {
			if err := operation.RequireApproval(now.Add(s.rules.approvalTTL())); err != nil {
				return nil, err
			}
		}
		operations = append(operations, operation)
	}
	return operations, nil
}

// approvalTTL is how long a held apply or rollout waits for a decision.
func (s *runRules) approvalTTL() time.Duration {
	if s.approval.TTL <= 0 {
		return time.Hour
	}
	return s.approval.TTL
}

// planKey reads the fingerprint key from an observation of the plan, the only
// place it is stored.
func (s *ConfigApplyService) planKey(ctx context.Context, plan *resource.ConfigPlan) ([]byte, error) {
	i := slices.IndexFunc(plan.Hosts, func(h resource.ConfigPlanHost) bool { return h.OperationID != "" })
	if i < 0 {
		return nil, errors.New("a config plan with changes has no Operation")
	}
	operation, err := s.operations.GetOperation(ctx, plan.WorkspaceID, plan.Hosts[i].OperationID)
	if err != nil {
		return nil, err
	}
	input, err := configv1.DecodeTaskInput(operation.Spec.Task.Input, false)
	if err != nil {
		return nil, errors.New("read the plan's fingerprint key")
	}
	return input.FingerprintKey, nil
}
