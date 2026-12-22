package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// A rollback is the assignment moved back to an earlier revision, followed by a
// normal plan and apply (docs/operator/execution.md, "Rolling back").
func rollbackDocument(content string, extra string) []byte {
	document := string(configDocument(content))
	if extra != "" {
		document += "  - id: extra\n    type: file\n    spec: " + extra + "\n"
	}
	return []byte(document)
}

// revisions publishes the documents as revisions 1.. of one Configuration and
// assigns revision pinned to every Host.
func revisions(t *testing.T, f *managedFixture, pinned uint64, documents ...[]byte) *resource.ConfigAssignment {
	t.Helper()
	ctx := context.Background()
	configuration, err := f.service.CreateConfiguration(ctx, f.operator, "motd", documents[0], nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	for i, document := range documents[1:] {
		if _, err := f.service.PublishConfigurationRevision(ctx, f.operator, configuration.ID, uint64(i+1), document, nil, nil, false); err != nil {
			t.Fatal(err)
		}
	}
	assignment, err := f.service.CreateConfigAssignment(ctx, f.operator, "motd", detect(configuration.ID, pinned, 3), "")
	if err != nil {
		t.Fatal(err)
	}
	return assignment
}

func moveTo(t *testing.T, f *managedFixture, assignment *resource.ConfigAssignment, revision uint64) *resource.ConfigAssignment {
	t.Helper()
	spec := assignment.ConfigAssignmentSpec
	spec.Revision = revision
	moved, err := f.service.UpdateConfigAssignment(context.Background(), f.operator, assignment.ID, assignment.ResourceVersion, spec, "")
	if err != nil {
		t.Fatal(err)
	}
	return moved
}

func driftedPlan(t *testing.T, f *managedFixture, items ...string) *ConfigPlanView {
	t.Helper()
	return observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult {
		var results []configv1.ItemResult
		for _, id := range items {
			results = append(results, drifted(id))
		}
		return results
	})
}

func itemIDs(input configv1.TaskInput) []string {
	var ids []string
	for _, item := range input.Items {
		ids = append(ids, item.ID)
	}
	return ids
}

func TestConfigRollbackIsANormalPlan(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 2)
		assignment := revisions(t, f, 2,
			rollbackDocument("before", ""),
			rollbackDocument("after", "{path: /etc/extra, content: new}"),
			rollbackDocument("before", "{path: /etc/extra, state: absent}"))
		forward := driftedPlan(t, f, "motd", "extra")
		applied, err := applyConfig(t, f, f.operator, forward.ID, forward.Hash)
		if err != nil || len(applied) != 1 {
			t.Fatalf("apply = %+v, %v", applied, err)
		}
		changed := func(id string) configv1.ItemResult {
			return configv1.ItemResult{ID: id, Type: configv1.TypeFile, Status: configv1.StatusChanged}
		}
		finishObserve(t, f, applied[0].ID, answerWith(changed("motd"), changed("extra")))

		// Moving the assignment back sends nothing, and the plan of the newer
		// revision can no longer be applied.
		assignment = moveTo(t, f, assignment, 1)
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("moving back queued %v", queued)
		}
		if _, err := f.service.ApplyConfigPlan(ctx, f.operator, forward.ID, forward.Hash); !errors.Is(err, resource.ErrConfigPlanNotApplicable) {
			t.Fatalf("apply of the newer plan = %v", err)
		}

		// The rollback changes what the earlier revision declares. The item
		// it does not have is not sent, so it stays on the Host.
		back := driftedPlan(t, f, "motd")
		if back.Revision != 1 {
			t.Fatalf("plan of revision %d", back.Revision)
		}
		applied, err = applyConfig(t, f, f.operator, back.ID, back.Hash)
		if err != nil || len(applied) != 1 {
			t.Fatalf("rollback = %+v, %v", applied, err)
		}
		input := applyInput(t, f, applied[0].ID)
		if !slices.Equal(itemIDs(input), []string{"motd"}) || !strings.Contains(string(input.Items[0].Spec), "before") {
			t.Fatalf("rollback sends %+v", input.Items)
		}
		finishObserve(t, f, applied[0].ID, answerWith(changed("motd")))
		if got := len(auditActions(t, f, domain.AuditConfigAssignmentApplied)); got != 2 {
			t.Errorf("audited applies = %d, want 2", got)
		}

		// Compensation: a new revision removes it explicitly.
		moveTo(t, f, assignment, 3)
		cleanup := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult {
			return []configv1.ItemResult{compliant("motd"), drifted("extra")}
		})
		applied, err = applyConfig(t, f, f.operator, cleanup.ID, cleanup.Hash)
		if err != nil || len(applied) != 1 {
			t.Fatalf("cleanup = %+v, %v", applied, err)
		}
		input = applyInput(t, f, applied[0].ID)
		if !slices.Equal(itemIDs(input), []string{"extra"}) || !strings.Contains(string(input.Items[0].Spec), "absent") {
			t.Fatalf("cleanup sends %+v", input.Items)
		}
	})
}

// Moving back during a rollout ends it: no further batch gets the newer
// revision, and the rollback can then be applied to every Host.
func TestConfigRollbackAbortsARollout(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setDependency(t, f.service, "identities", f.stores.Access)
		approvalHosts(t, f, 3)
		assignment := revisions(t, f, 2, rollbackDocument("before", ""), rollbackDocument("after", ""))
		forward := driftedPlan(t, f, "motd")
		started, err := f.service.StartConfigRollout(ctx, f.operator, forward.ID, forward.Hash, resource.ConfigRolloutSettings{BatchSize: 1})
		if err != nil {
			t.Fatal(err)
		}
		rollout, _ := stepRollout(t, f, started.RolloutID, time.Now())
		if rollout.ReleasedBatch != 1 {
			t.Fatalf("rollout = %+v", rollout)
		}
		finishBatch(t, f, rollout, resource.TargetSucceeded)

		moveTo(t, f, assignment, 1)
		rollout, _ = stepRollout(t, f, started.RolloutID, time.Now())
		if rollout.State != resource.RolloutAborted || rollout.ReleasedBatch != 1 {
			t.Fatalf("rollout = %+v", rollout)
		}
		if queued := queuedIDs(t, f); len(queued) != 0 {
			t.Fatalf("the aborted rollout queued %v", queued)
		}

		back := driftedPlan(t, f, "motd")
		applied, err := applyConfig(t, f, f.operator, back.ID, back.Hash)
		if err != nil || len(applied) != 1 || len(applied[0].Spec.Targets) != 3 {
			t.Fatalf("rollback = %+v, %v", applied, err)
		}
	})
}
