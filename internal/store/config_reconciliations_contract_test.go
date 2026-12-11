package store_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func testConfigReconciliations(t *testing.T, f *fixture) {
	ctx := context.Background()
	repository := f.stores.ResourceHosts.(resource.ConfigurationRepository)
	history := f.stores.ResourceHosts.(resource.ConfigReconciliationRepository)
	other := f.newWorkspace(t, "other-reconciliations")
	web := createConfiguration(t, repository, 1, "web-reconciled")
	foreign := createConfiguration(t, repository, other, "foreign-reconciled")
	build := func(workspaceID domain.WorkspaceID, configuration resource.ID, name string) *resource.ConfigAssignment {
		t.Helper()
		assignment, err := resource.NewConfigAssignment(workspaceID, name, resource.ConfigAssignmentSpec{ConfigurationID: configuration, Revision: 1,
			Targets: domain.TargetRule{All: true}, MaxTargets: 5}, 1, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if err := repository.CreateConfigAssignment(ctx, assignment); err != nil {
			t.Fatal(err)
		}
		return assignment
	}
	first, second, foreigner := build(1, web.ID, "first"), build(1, web.ID, "second"), build(other, foreign.ID, "foreigner")

	workspaces, err := history.ListConfigWorkspaces(ctx, 0, 10)
	if err != nil || !slices.Contains(workspaces, 1) || !slices.Contains(workspaces, other) || !slices.IsSorted(workspaces) {
		t.Fatalf("workspaces = %v, %v", workspaces, err)
	}
	if after, err := history.ListConfigWorkspaces(ctx, other, 10); err != nil || slices.Contains(after, other) || slices.Contains(after, 1) {
		t.Fatalf("workspaces after %d = %v, %v", other, after, err)
	}

	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	due := func(workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID) []resource.ID {
		t.Helper()
		found, err := history.ListConfigAssignmentsDueForCheck(ctx, workspaceID, cutoff, after, 10)
		if err != nil {
			t.Fatal(err)
		}
		var ids []resource.ID
		for _, assignment := range found {
			ids = append(ids, assignment.ID)
		}
		return ids
	}
	// Nothing was ever checked: both are due, in ID order, in their workspace only.
	ids := due(1, now, "")
	if len(ids) != 2 || !slices.Contains(ids, first.ID) || !slices.Contains(ids, second.ID) || !slices.IsSorted(ids) {
		t.Fatalf("due before any check = %v", ids)
	}
	if got := due(other, now, ""); len(got) != 1 || got[0] != foreigner.ID {
		t.Fatalf("due in another workspace = %v", got)
	}
	if got := due(1, now, ids[0]); len(got) != 1 || got[0] != ids[1] {
		t.Fatalf("due after %s = %v", ids[0], got)
	}

	plan := &resource.ConfigPlan{ID: mustID(t), WorkspaceID: 1}
	checked, err := resource.NewConfigReconciliation(first, plan, "", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := history.RecordConfigReconciliation(ctx, checked); err != nil {
		t.Fatal(err)
	}
	refusedAt := now.Add(time.Minute)
	refused, err := resource.NewConfigReconciliation(first, nil, "the target rule matches no hosts", refusedAt)
	if err != nil {
		t.Fatal(err)
	}
	if err := history.RecordConfigReconciliation(ctx, refused); err != nil {
		t.Fatal(err)
	}
	invalid := *refused
	invalid.ID, invalid.Message = mustID(t), ""
	if err := history.RecordConfigReconciliation(ctx, &invalid); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("a refusal without a reason = %v", err)
	}

	// A check is due again once it is older than the interval.
	if got := due(1, now.Add(-time.Hour), ""); !slices.Equal(got, []resource.ID{second.ID}) {
		t.Fatalf("due with the first checked = %v", got)
	}
	if got := due(1, refusedAt, ""); !slices.Contains(got, first.ID) {
		t.Fatalf("a check made exactly at the cutoff is not newer than it: due = %v", got)
	}

	list, err := history.ListConfigReconciliations(ctx, 1, first.ID, 10)
	if err != nil || len(list) != 2 || list[0].ID != refused.ID || list[0].Outcome != resource.ReconcileRefused || list[0].Message == "" ||
		list[1].ID != checked.ID || list[1].PlanID != plan.ID || list[1].Outcome != resource.ReconcileObserving ||
		!list[1].StartedAt.Equal(now) || list[1].AssignmentVersion != first.ResourceVersion {
		t.Fatalf("history = %+v, %v", list, err)
	}
	if list, err := history.ListConfigReconciliations(ctx, other, first.ID, 10); err != nil || len(list) != 0 {
		t.Fatalf("another workspace's history = %+v, %v", list, err)
	}
	if list, err := history.ListConfigReconciliations(ctx, 1, first.ID, 1); err != nil || len(list) != 1 || list[0].ID != refused.ID {
		t.Fatalf("limited history = %+v, %v", list, err)
	}

	if err := repository.DeleteConfigAssignment(ctx, 1, first.ID, first.ResourceVersion); err != nil {
		t.Fatal(err)
	}
	if list, err := history.ListConfigReconciliations(ctx, 1, first.ID, 10); err != nil || len(list) != 0 {
		t.Fatalf("history of a deleted assignment = %+v, %v", list, err)
	}
}

func mustID(t *testing.T) resource.ID {
	t.Helper()
	id, err := resource.NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}
