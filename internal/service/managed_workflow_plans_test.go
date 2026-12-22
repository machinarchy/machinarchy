package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

const applyThenCheck = `apiVersion: machinarchy.io/workflow/v1
stages:
  - steps:
      - {id: deploy, kind: apply, assignment: web}
      - {id: verify, kind: health_check, assignment: web, delaySeconds: 30}
      - {id: start, kind: run, argv: [echo, start], timeoutSeconds: 60}
`

// plannedWorkflow stores applyThenCheck, assigns two items to n new Hosts and
// returns settings with a reviewed plan, in which the first Host has one drifted
// item and every other Host none.
func plannedWorkflow(t *testing.T, f *managedFixture, n, batch int) (resource.WorkflowRunSettings, *resource.ConfigAssignment) {
	t.Helper()
	setDependency(t, f.service, "identities", f.stores.Access)
	ids := approvalHosts(t, f, n)
	assignment := assign(t, f, "web", domain.TargetRule{All: true}, "motd", "other")
	if _, err := f.service.CreateWorkflow(context.Background(), f.operator, "maintain", []byte(applyThenCheck)); err != nil {
		t.Fatal(err)
	}
	plan := observedPlan(t, f, "web", func(host resource.ID) []configv1.ItemResult {
		if host == ids[0] {
			return []configv1.ItemResult{drifted("motd"), compliant("other")}
		}
		return []configv1.ItemResult{compliant("motd"), compliant("other")}
	})
	return resource.WorkflowRunSettings{HostIDs: ids, BatchSize: batch,
		Plans: []resource.WorkflowPlanReference{{PlanID: plan.ID, Hash: plan.Hash}}}, assignment
}

// finishCheck answers the one queued observation.
func finishCheck(t *testing.T, f *managedFixture, items ...configv1.ItemResult) {
	t.Helper()
	queued := queuedIDs(t, f)
	if len(queued) != 1 {
		t.Fatalf("queued = %v, want one check", queued)
	}
	for id := range queued {
		if input := planInput(t, f, id); len(input.Items) != 2 {
			t.Fatalf("the check asks for %+v", input.Items)
		}
		finishObserve(t, f, id, answerWith(items...))
	}
}

func TestWorkflowRunAppliesThePlanAndChecksIt(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		settings, assignment := plannedWorkflow(t, f, 2, 2)
		started, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if err != nil {
			t.Fatal(err)
		}
		id := started.ID
		settle(t, f, id, now)

		// Only the drifted item is sent, only to the Host that has it.
		apply := finishStep(t, f)
		input := applyInput(t, f, apply.ID)
		if apply.Spec.Task.Name != agentv1.TaskConfigApply || len(apply.Spec.Targets) != 1 || apply.Spec.Targets[0].HostID != settings.HostIDs[0] ||
			len(input.Items) != 1 || input.Items[0].ID != "motd" || input.Items[0].Fingerprint != drifted("motd").Fingerprint {
			t.Fatalf("apply = %+v, %+v", apply.Spec.Targets, input.Items)
		}
		view, err := f.service.GetConfigApply(ctx, f.owner, settings.Plans[0].PlanID)
		if err != nil || view.State != ConfigApplyPending {
			t.Fatalf("apply view during the run = %+v, %v", view, err)
		}
		// While the run is unfinished the assignment takes no other apply.
		if _, err := f.service.ApplyConfigPlan(ctx, f.operator, settings.Plans[0].PlanID, settings.Plans[0].Hash); !errors.Is(err, resource.ErrConfigApplyInProgress) {
			t.Fatalf("a second apply = %v", err)
		}

		// The check waits for its delay.
		run := settle(t, f, id, now)
		if run.CheckAt == nil || len(queuedIDs(t, f)) != 0 || run.Results[1].State != resource.WorkflowStepSucceeded {
			t.Fatalf("before the delay = %+v", run)
		}
		later := now.Add(time.Minute)
		settle(t, f, id, later)
		finishCheck(t, f, compliant("motd"), compliant("other"))
		settle(t, f, id, later)
		finishStep(t, f)
		if run := settle(t, f, id, later); run.State != resource.WorkflowRunCompleted || run.TotalFailures != 0 {
			t.Fatalf("run = %+v", run)
		}
		// The ended run no longer locks the assignment.
		if _, err := f.service.PlanConfigAssignment(ctx, f.operator, assignment.Name); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.ApplyConfigPlan(ctx, f.operator, settings.Plans[0].PlanID, settings.Plans[0].Hash); err != nil {
			t.Fatalf("apply after the run = %v", err)
		}
	})
}

func TestWorkflowRunFailedHealthCheckStopsTheRun(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		settings, _ := plannedWorkflow(t, f, 2, 1)
		started, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if err != nil {
			t.Fatal(err)
		}
		settle(t, f, started.ID, now)
		finishStep(t, f)
		settle(t, f, started.ID, now)
		later := now.Add(time.Minute)
		settle(t, f, started.ID, later)
		finishCheck(t, f, drifted("motd"), compliant("other"))
		run := settle(t, f, started.ID, later)
		if run.State != resource.WorkflowRunPaused || run.Hosts[0].ErrorClass != rolloutNotCompliant ||
			run.Hosts[1].State != resource.WorkflowHostPending || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after the failed check = %+v", run)
		}
	})
}

func TestWorkflowRunPlanRules(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		settings, assignment := plannedWorkflow(t, f, 2, 2)
		start := func(change func(*resource.WorkflowRunSettings)) error {
			changed := settings
			change(&changed)
			_, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", changed)
			return err
		}
		if err := start(func(s *resource.WorkflowRunSettings) { s.Plans = nil }); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("without a plan = %v", err)
		}
		if err := start(func(s *resource.WorkflowRunSettings) {
			s.Plans = []resource.WorkflowPlanReference{{PlanID: s.Plans[0].PlanID, Hash: "other"}}
		}); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("a hash nobody reviewed = %v", err)
		}
		if err := start(func(s *resource.WorkflowRunSettings) { s.Plans = append(s.Plans, s.Plans[0]) }); !errors.Is(err, domain.ErrInvalidInput) {
			t.Fatalf("a plan given twice = %v", err)
		}

		// The approval policy for an apply holds the run.
		setRunApproval(f.service, domain.RunApprovalPolicy{Programs: []string{agentv1.TaskConfigApply}})
		held, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if err != nil || held.State != resource.WorkflowRunPendingApproval || len(held.Plans) != 2 {
			t.Fatalf("held = %+v, %v", held, err)
		}
		if run := settle(t, f, held.ID, time.Now()); run.Batch != 0 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("unapproved = %+v", run)
		}
		if _, err := f.service.ApproveWorkflowRun(ctx, f.owner, held.ID, ""); err != nil {
			t.Fatal(err)
		}

		// A changed assignment ends the run before it sends anything.
		spec := assignment.ConfigAssignmentSpec
		spec.MaxTargets++
		if _, err := f.service.UpdateConfigAssignment(ctx, f.operator, assignment.ID, assignment.ResourceVersion, spec, ""); err != nil {
			t.Fatal(err)
		}
		if run := settle(t, f, held.ID, time.Now()); run.State != resource.WorkflowRunAborted || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("after the change = %+v", run)
		}
	})
}
