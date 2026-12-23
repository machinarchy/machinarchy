package service

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Enforcement on the rollout and workflow paths (ADR-092 §3).

// enforceNoEtc creates a Config Policy that blocks the files under /etc, and
// returns a function that publishes its next revision.
func enforceNoEtc(t *testing.T, f *managedFixture) func(mode, path string) {
	t.Helper()
	ctx := context.Background()
	policy, err := f.service.CreateConfigPolicy(ctx, f.owner, "no-etc", forbidding("enforce", "/etc"))
	if err != nil {
		t.Fatal(err)
	}
	latest := uint64(1)
	return func(mode, path string) {
		t.Helper()
		if _, err := f.service.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, latest, forbidding(mode, path)); err != nil {
			t.Fatal(err)
		}
		latest++
	}
}

// lastDecision requires the newest decision of the assignment to be of path and
// outcome.
func lastDecision(t *testing.T, f *managedFixture, assignment resource.ID, path, outcome string) {
	t.Helper()
	found := policyDecisions(t, f, assignment)
	if len(found) == 0 || found[0].Path != path || found[0].Outcome != outcome {
		t.Fatalf("decisions = %+v, want %s %s", found, path, outcome)
	}
}

func TestConfigPolicyBlocksRolloutStart(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("motd")} })
		publish := enforceNoEtc(t, f)
		settings := resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 1}

		if _, err := f.service.StartConfigRollout(ctx, f.operator, plan.ID, plan.Hash, settings); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("start = %v", err)
		}
		if activeRollouts(t, f) != 0 {
			t.Fatal("a blocked rollout was stored")
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathRolloutStart, resource.ConfigPolicyBlocked)

		publish("enforce", "/srv")
		if _, err := f.service.StartConfigRollout(ctx, f.operator, plan.ID, plan.Hash, settings); err != nil {
			t.Fatal(err)
		}
	})
}

func TestConfigPolicyPausesRolloutBatchAndRefusesResume(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		apply := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 1})
		id, assignment := apply.RolloutID, apply.AssignmentID
		publish := enforceNoEtc(t, f)

		// A database error releases nothing and leaves the rollout as it was.
		repository, broken := f.service.policyGate.configPolicies, errors.New("database is gone")
		setDependency(t, f.service, "configPolicies", unreadablePolicies{repository, broken})
		if _, _, err := f.service.StepConfigRollout(ctx, f.owner.WorkspaceID, id, now); !errors.Is(err, broken) || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("step with a broken database = %v", err)
		}
		setDependency(t, f.service, "configPolicies", repository)

		rollout, _ := stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutPaused || rollout.ReleasedBatch != 0 || len(queuedIDs(t, f)) != 0 ||
			!strings.Contains(rollout.Reason, `policy "no-etc" revision 1 rule "etc"`) {
			t.Fatalf("blocked batch = %+v", rollout)
		}
		lastDecision(t, f, assignment, resource.ConfigPolicyPathRolloutBatch, resource.ConfigPolicyBlocked)
		if events := auditActions(t, f, domain.AuditConfigPolicyBlocked); len(events) != 1 {
			t.Fatalf("audit = %+v", events)
		}
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("resume = %v", err)
		}
		lastDecision(t, f, assignment, resource.ConfigPolicyPathRolloutResume, resource.ConfigPolicyBlocked)

		publish("enforce", "/srv")
		if _, err := f.service.ResumeConfigRollout(ctx, f.operator, id); err != nil {
			t.Fatal(err)
		}
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 1 {
			t.Fatalf("allowed batch = %+v", rollout)
		}
		lastDecision(t, f, assignment, resource.ConfigPolicyPathRolloutBatch, resource.ConfigPolicyAllowed)

		// A revision published between batches stops the next one.
		publish("enforce", "/etc")
		finishBatch(t, f, rollout, resource.TargetSucceeded)
		rollout, _ = stepRollout(t, f, id, now)
		if rollout.State != resource.RolloutPaused || rollout.ReleasedBatch != 1 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("second batch = %+v", rollout)
		}
	})
}

func TestConfigPolicyBlocksRolloutApproval(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1, TTL: time.Hour})
		apply := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1, FailureThreshold: 1})
		publish := enforceNoEtc(t, f)

		if _, err := f.service.ApproveConfigRollout(ctx, f.owner, apply.RolloutID, resource.RolloutStageFirst); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("approval = %v", err)
		}
		held, err := f.service.GetConfigRollout(ctx, f.owner, apply.RolloutID)
		if err != nil || held.State != resource.RolloutPendingApproval || held.Approval.Decision != "" {
			t.Fatalf("a blocked approval left %+v, %v", held, err)
		}
		lastDecision(t, f, apply.AssignmentID, resource.ConfigPolicyPathRolloutApproval, resource.ConfigPolicyBlocked)

		publish("report", "/etc")
		if _, err := f.service.ApproveConfigRollout(ctx, f.owner, apply.RolloutID, resource.RolloutStageFirst); err != nil {
			t.Fatal(err)
		}
	})
}

func TestConfigPolicyBlocksWorkflowStartAndApplyStep(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		now := time.Now()
		settings, assignment := plannedWorkflow(t, f, 2, 2)
		publish := enforceNoEtc(t, f)

		if _, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings); !errors.Is(err, resource.ErrConfigPolicyBlocked) {
			t.Fatalf("start = %v", err)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathWorkflowStart, resource.ConfigPolicyBlocked)

		// Nothing of the refused run holds the Hosts.
		publish("report", "/etc")
		started, err := f.service.StartWorkflowRun(ctx, f.operator, "maintain", settings)
		if err != nil {
			t.Fatal(err)
		}
		publish("enforce", "/etc")
		run := settle(t, f, started.ID, now)
		if run.State != resource.WorkflowRunPaused || len(run.Results) != 0 || len(queuedIDs(t, f)) != 0 ||
			!strings.Contains(run.Reason, `step deploy: `) || !strings.Contains(run.Reason, `policy "no-etc"`) {
			t.Fatalf("blocked step = %+v", run)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathWorkflowStep, resource.ConfigPolicyBlocked)

		publish("enforce", "/srv")
		if _, err := f.service.ResumeWorkflowRun(ctx, f.operator, started.ID); err != nil {
			t.Fatal(err)
		}
		settle(t, f, started.ID, now)
		if len(queuedIDs(t, f)) != 1 {
			t.Fatalf("allowed step queued %v", queuedIDs(t, f))
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathWorkflowStep, resource.ConfigPolicyAllowed)
	})
}

// A blocked apply step lets nothing else of its parallel stage start.
func TestConfigPolicyBlocksAParallelStage(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		settings, _ := plannedWorkflow(t, f, 1, 1)
		if _, err := f.service.CreateWorkflow(ctx, f.operator, "together", []byte(`apiVersion: machinarchy.io/workflow/v1
stages:
  - parallel: true
    steps:
      - {id: notify, kind: run, argv: [echo, notify], timeoutSeconds: 60}
      - {id: deploy, kind: apply, assignment: web}
`)); err != nil {
			t.Fatal(err)
		}
		started, err := f.service.StartWorkflowRun(ctx, f.operator, "together", settings)
		if err != nil {
			t.Fatal(err)
		}
		enforceNoEtc(t, f)
		run := settle(t, f, started.ID, time.Now())
		if run.State != resource.WorkflowRunPaused || len(run.Results) != 0 || len(queuedIDs(t, f)) != 0 {
			t.Fatalf("stage = %+v", run)
		}
	})
}

func TestConfigPolicyLeavesBlockedHostsOutOfEnforceMode(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		setDependency(t, f.service, "identities", f.stores.Access)
		hosts := approvalHosts(t, f, 2)
		assignment := enforcing(t, f, "motd")
		ctx := context.Background()
		scoped := func(ids ...resource.ID) []byte {
			var names []string
			for _, id := range ids {
				names = append(names, string(id))
			}
			return append([]byte("scope: {hosts: ["+strings.Join(names, ", ")+"]}\n"), forbidding("enforce", "/etc")...)
		}
		policy, err := f.service.CreateConfigPolicy(ctx, f.owner, "no-etc", scoped(hosts...))
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC().Truncate(time.Second)

		// Every Host blocked: nothing is sent and no attempt is used.
		got, _ := enforceRound(t, f, assignment, now, drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceHeld || !strings.Contains(got.Message, `policy "no-etc" revision 1 rule "etc"`) {
			t.Fatalf("all blocked = %+v", got)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 0 {
			t.Fatalf("attempts of blocked Hosts = %v", counts)
		}
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 0 {
			t.Fatalf("an apply was requested: %+v", events)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathEnforce, resource.ConfigPolicyBlocked)

		// A database error sends nothing and leaves the check to be handled.
		entry, err := f.service.CheckConfigAssignment(ctx, assignment, now.Add(enforceInterval))
		if err != nil || entry == nil {
			t.Fatalf("check = %+v, %v", entry, err)
		}
		plan, err := f.service.configReader.configurations.GetConfigPlan(ctx, assignment.WorkspaceID, entry.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		done := map[resource.ID]bool{}
		for _, host := range plan.Hosts {
			if !done[host.OperationID] {
				done[host.OperationID] = true
				finishObserve(t, f, host.OperationID, answerWith(drifted("motd")))
			}
		}
		repository, broken := f.service.policyGate.configPolicies, errors.New("database is gone")
		setDependency(t, f.service, "configPolicies", unreadablePolicies{repository, broken})
		if _, err := f.service.EnforceConfigCheck(ctx, *entry, enforceInterval, now.Add(enforceInterval)); !errors.Is(err, broken) {
			t.Fatalf("database error = %v", err)
		}
		setDependency(t, f.service, "configPolicies", repository)
		if events := auditActions(t, f, domain.AuditConfigAssignmentApplied); len(events) != 0 {
			t.Fatalf("an apply was requested: %+v", events)
		}

		// One Host blocked: the other is applied.
		if _, err := f.service.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 1, scoped(hosts[1])); err != nil {
			t.Fatal(err)
		}
		got, _ = enforceRound(t, f, assignment, now.Add(2*enforceInterval), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying || !strings.Contains(got.Message, "blocks 1 Host(s)") {
			t.Fatalf("one blocked = %+v", got)
		}
		if counts := attemptsOf(t, f, assignment); len(counts) != 1 || counts[string(hosts[0])+"/motd"] != 1 {
			t.Fatalf("attempts = %v", counts)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathEnforce, resource.ConfigPolicyBlocked)

		// Allowed: the decision is stored with the Operations.
		if _, err := f.service.PublishConfigPolicyRevision(ctx, f.owner, policy.ID, 2, forbidding("enforce", "/srv")); err != nil {
			t.Fatal(err)
		}
		got, _ = enforceRound(t, f, assignment, now.Add(10*enforceInterval), drifted("motd"))
		if got == nil || got.Outcome != resource.EnforceApplying {
			t.Fatalf("allowed = %+v", got)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathEnforce, resource.ConfigPolicyAllowed)
	})
}

func TestConfigPolicyWithholdsAndWithdrawsCatalogs(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		catalogFixture(t, f, 2)
		assignment := localAssignment(t, f, nil)
		publish := enforceNoEtc(t, f)
		now := time.Now().UTC().Truncate(time.Second)
		catalogs := func(at time.Time) []resource.ConfigCatalog {
			t.Helper()
			if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, at); err != nil {
				t.Fatal(err)
			}
			list, err := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID)
			if err != nil {
				t.Fatal(err)
			}
			return list
		}

		// Blocked: nothing is signed, and the decision is stored once.
		if list := catalogs(now); len(list) != 0 {
			t.Fatalf("catalogs of blocked Hosts = %d", len(list))
		}
		catalogs(now.Add(time.Minute))
		if found := policyDecisions(t, f, assignment.ID); len(found) != 1 || found[0].PlanID != "" || found[0].BlockedHosts() != 2 {
			t.Fatalf("decisions = %+v", found)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathCatalog, resource.ConfigPolicyBlocked)

		// Allowed: signed, with the decision.
		publish("enforce", "/srv")
		list := catalogs(now.Add(2 * time.Minute))
		if len(list) != 2 || list[0].Delivery != resource.CatalogInstalling {
			t.Fatalf("allowed catalogs = %+v", list)
		}
		lastDecision(t, f, assignment.ID, resource.ConfigPolicyPathCatalog, resource.ConfigPolicyAllowed)

		// A database error changes nothing.
		repository, broken := f.service.policyGate.configPolicies, errors.New("database is gone")
		setDependency(t, f.service, "configPolicies", unreadablePolicies{repository, broken})
		if err := f.service.SyncConfigCatalogs(ctx, assignment.WorkspaceID, now.Add(40*time.Minute)); !errors.Is(err, broken) {
			t.Fatalf("database error = %v", err)
		}
		setDependency(t, f.service, "configPolicies", repository)
		held, err := f.service.ConfigCatalogService.catalogs.ListConfigCatalogs(ctx, assignment.WorkspaceID, assignment.ID)
		if err != nil || len(held) != 2 || held[0].Revision != 1 || held[0].Delivery != resource.CatalogInstalling {
			t.Fatalf("after a database error = %+v, %v", held, err)
		}

		// Blocked again: the held catalogs are withdrawn.
		publish("enforce", "/etc")
		list = catalogs(now.Add(3 * time.Minute))
		if len(list) != 2 || list[0].Delivery != resource.CatalogRemoving || list[1].Delivery != resource.CatalogRemoving {
			t.Fatalf("withdrawn = %+v", list)
		}
	})
}
