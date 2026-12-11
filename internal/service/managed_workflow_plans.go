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

// The apply and health_check steps of a workflow run (ADR-088 §2, §4). Each
// acts on a plan its caller reviewed before creating the run; the run never
// plans by itself.

// workflowRunPlans checks the reviewed plans of a new run and fixes what each
// apply and health_check step will do on each of targets. It needs exactly one
// plan for each assignment the steps name, covering every Host.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *WorkflowStepService) workflowRunPlans(ctx context.Context, principal domain.Principal, document resource.WorkflowDocument,
	settings resource.WorkflowRunSettings, targets []resource.OperationTargetSpec) ([]resource.WorkflowRunPlan, error) {
	invalid := func(format string, args ...any) error {
		return fmt.Errorf("%w: %s", domain.ErrInvalidInput, fmt.Sprintf(format, args...))
	}
	given := map[resource.ID]*reviewed{}
	hashes := map[resource.ID]string{}
	for _, reference := range settings.Plans {
		plan, err := s.applyService.reviewedPlan(ctx, principal, reference.PlanID, reference.Hash)
		if err != nil {
			return nil, err
		}
		if given[plan.assignment.ID] != nil {
			return nil, invalid("give one plan for each assignment")
		}
		given[plan.assignment.ID], hashes[plan.assignment.ID] = plan, reference.Hash
	}
	var plans []resource.WorkflowRunPlan
	used := map[resource.ID]bool{}
	for _, step := range document.Steps() {
		if step.Kind != resource.StepApply && step.Kind != resource.StepHealthCheck {
			continue
		}
		if s.configurations == nil {
			return nil, errNoConfigurations
		}
		assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, step.Assignment)
		if err != nil {
			return nil, err
		}
		reviewed := given[assignment.ID]
		if reviewed == nil {
			return nil, invalid("step %s needs a reviewed plan of assignment %s", step.ID, assignment.Name)
		}
		used[assignment.ID] = true
		apply := step.Kind == resource.StepApply
		switch {
		case apply && reviewed.assignment.Mode == resource.ModeEnforce:
			return nil, invalid("step %s: an assignment in enforce mode cannot be applied by a workflow", step.ID)
		case apply && reviewed.assignment.ExceedsBatchLimit(settings.BatchSize):
			return nil, invalid("batchSize is more than the maxBatchSize %d of assignment %s", reviewed.assignment.MaxBatchSize, assignment.Name)
		}
		plan := resource.WorkflowRunPlan{StepID: step.ID, Apply: apply, AssignmentID: assignment.ID,
			AssignmentVersion: reviewed.plan.AssignmentVersion, PlanID: reviewed.plan.ID, Hash: hashes[assignment.ID]}
		for _, target := range targets {
			if err := planCovers(reviewed, target); err != nil {
				return nil, err
			}
			if !apply {
				continue
			}
			for _, change := range reviewed.changes[target.HostID] {
				if plan.Changes == nil {
					plan.Changes = map[resource.ID][]resource.ConfigRolloutItem{}
				}
				plan.Changes[target.HostID] = append(plan.Changes[target.HostID],
					resource.ConfigRolloutItem{ID: change.itemID, Fingerprint: change.fingerprint})
			}
		}
		plans = append(plans, plan)
	}
	if len(used) != len(given) {
		return nil, invalid("a plan is given for an assignment no step names")
	}
	return plans, nil
}

// planCovers requires the plan to have observed every item of the Host, as the
// Host is now.
func planCovers(reviewed *reviewed, target resource.OperationTargetSpec) error {
	i := slices.IndexFunc(reviewed.view.Hosts, func(h ConfigPlanHostView) bool { return h.HostID == target.HostID })
	if i < 0 || reviewed.view.Hosts[i].State != ConfigHostObserved ||
		slices.ContainsFunc(reviewed.view.Hosts[i].Items, func(item ConfigPlanItemView) bool {
			return item.Status != configv1.StatusCompliant && item.Status != configv1.StatusDrifted
		}) {
		return notApplicable("it did not observe every item of host %s", target.DisplayName)
	}
	j := slices.IndexFunc(reviewed.plan.Hosts, func(h resource.ConfigPlanHost) bool { return h.Target.HostID == target.HostID })
	if j < 0 {
		return notApplicable("it does not cover host %s", target.DisplayName)
	}
	if planned := reviewed.plan.Hosts[j].Target; planned.HostGeneration != target.HostGeneration ||
		planned.AccessProfileID != target.AccessProfileID || planned.AccessProfileRevision != target.AccessProfileRevision {
		return notApplicable("host %s or its access profile changed since", target.DisplayName)
	}
	return nil
}

// workflowHalt stops a run: paused when it can be resumed, aborted when not.
type workflowHalt struct {
	state  resource.WorkflowRunState
	reason string
}

func haltPaused(format string, args ...any) *workflowHalt {
	return &workflowHalt{resource.WorkflowRunPaused, fmt.Sprintf(format, args...)}
}

func haltAborted(reason string) *workflowHalt {
	return &workflowHalt{resource.WorkflowRunAborted, reason}
}

// openedPlan is a step's plan with what holds around it now.
type openedPlan struct {
	assignment *resource.ConfigAssignment
	plan       *resource.ConfigPlan
	parsed     *resource.ParsedConfiguration
	matched    []resource.Host
	conflicts  map[resource.ID][]resource.ConfigPlanConflict
}

// openWorkflowPlan reads what a plan needs before anything is sent to hosts.
func (s *WorkflowStepService) openWorkflowPlan(ctx context.Context, run *resource.WorkflowRun, planned resource.WorkflowRunPlan,
	hosts []resource.ID) (*openedPlan, *workflowHalt, error) {
	assignment, err := s.configurations.GetConfigAssignment(ctx, run.WorkspaceID, string(planned.AssignmentID))
	if errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		return nil, haltAborted("an assignment of the run was deleted"), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if assignment.ResourceVersion != planned.AssignmentVersion {
		return nil, haltAborted("assignment " + assignment.Name + " changed since the plan"), nil
	}
	plan, err := s.configurations.GetConfigPlan(ctx, run.WorkspaceID, planned.PlanID)
	if errors.Is(err, resource.ErrConfigPlanNotFound) {
		return nil, haltAborted("a plan of the run is gone"), nil
	}
	if err != nil {
		return nil, nil, err
	}
	parsed, err := s.reader.parsedRevision(ctx, run.WorkspaceID, assignment)
	if err != nil {
		return nil, nil, err
	}
	if parsed.SHA256 != plan.DocumentSHA256 {
		return nil, haltPaused("the revision of assignment %s is not the planned one", assignment.Name), nil
	}
	if planned.Apply && assignment.ExceedsBatchLimit(len(hosts)) {
		return nil, haltPaused("the batch has %d hosts, more than the maxBatchSize %d of assignment %s",
			len(hosts), assignment.MaxBatchSize, assignment.Name), nil
	}
	set, err := s.targets.resolveTargets(ctx, run.WorkspaceID, assignment.Targets)
	if errors.Is(err, resource.ErrHostGroupNotFound) {
		return nil, haltPaused("a group of the target rule of assignment %s is gone", assignment.Name), nil
	}
	if err != nil {
		return nil, nil, err
	}
	if len(set.Matched) > assignment.MaxTargets {
		return nil, haltPaused("assignment %s matches %d hosts, more than maxTargets %d", assignment.Name, len(set.Matched), assignment.MaxTargets), nil
	}
	conflicts, err := s.planService.planConflicts(ctx, assignment, parsed, hosts)
	if err != nil {
		return nil, nil, err
	}
	return &openedPlan{assignment: assignment, plan: plan, parsed: parsed, matched: set.Matched, conflicts: conflicts}, nil, nil
}

// refusal says why the step of planned may send nothing to the Host, "" if it
// may: the assignment no longer matches it, or an item is now also managed by
// another assignment.
func (o *openedPlan) refusal(planned resource.WorkflowRunPlan, host resource.ID) string {
	if !slices.ContainsFunc(o.matched, func(h resource.Host) bool { return h.Metadata.ID == host }) {
		return rolloutNotMatched
	}
	if slices.ContainsFunc(o.conflicts[host], func(c resource.ConfigPlanConflict) bool {
		return !planned.Apply || slices.ContainsFunc(planned.Changes[host], func(item resource.ConfigRolloutItem) bool { return item.ID == c.ItemID })
	}) {
		return rolloutConflict
	}
	return ""
}

// applyOperations builds the config.apply Operations of an apply step, which
// send only the planned changes.
func (s *WorkflowStepService) applyOperations(ctx context.Context, principal domain.Principal, opened *openedPlan,
	planned resource.WorkflowRunPlan, targets []resource.OperationTargetSpec) ([]*resource.Operation, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	changes := map[resource.ID][]plannedChange{}
	for _, target := range targets {
		for _, item := range planned.Changes[target.HostID] {
			changes[target.HostID] = append(changes[target.HostID], plannedChange{itemID: item.ID, fingerprint: item.Fingerprint})
		}
	}
	// The run's approval, or the policy asking for none, covers the apply.
	return s.applyService.newApplyOperations(ctx, principal, opened.plan, opened.parsed, targets, changes, true)
}

// checkOperations builds the config.observe Operations of a health_check step,
// which ask for every item of the planned revision.
func (s *WorkflowStepService) checkOperations(ctx context.Context, principal domain.Principal, opened *openedPlan,
	targets []resource.OperationTargetSpec, now time.Time) ([]*resource.Operation, error) {
	if len(targets) == 0 {
		return nil, nil
	}
	items, _ := observeItems(opened.parsed, nil)
	key, err := s.applyService.planKey(ctx, opened.plan)
	if err != nil {
		return nil, err
	}
	input, err := json.Marshal(configv1.TaskInput{FingerprintKey: key, Items: items})
	if err != nil {
		return nil, fmt.Errorf("encode %s input: %w", agentv1.TaskConfigObserve, err)
	}
	operation, err := resource.NewOperation(opened.plan.WorkspaceID, resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID},
		resource.OperationSpec{Targets: targets, Task: resource.TaskSpec{Name: agentv1.TaskConfigObserve, Input: input}}, now.UTC())
	if err != nil {
		return nil, err
	}
	return []*resource.Operation{operation}, nil
}
