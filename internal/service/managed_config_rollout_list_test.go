package service

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestListConfigRollouts(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		setRunApproval(f.service, domain.RunApprovalPolicy{MinTargets: 1})
		first := requestRollout(t, f, 2, resource.ConfigRolloutSettings{BatchSize: 1}).RolloutID
		// A finished rollout makes room for another of the same assignment.
		if _, err := f.service.AbortConfigRollout(ctx, f.operator, first); err != nil {
			t.Fatal(err)
		}
		view, err := f.service.GetConfigRollout(ctx, f.reader, first)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := f.service.configReader.configurations.GetConfigPlan(ctx, f.owner.WorkspaceID, view.PlanID)
		if err != nil {
			t.Fatal(err)
		}
		detailed, err := f.service.configPlanView(ctx, plan, true)
		if err != nil {
			t.Fatal(err)
		}
		second, err := f.service.StartConfigRollout(ctx, f.operator, view.PlanID, detailed.Hash,
			resource.ConfigRolloutSettings{BatchSize: 2})
		if err != nil {
			t.Fatal(err)
		}

		list := func(principal domain.Principal, filter resource.ConfigRolloutListFilter) *resource.Page[resource.ConfigRolloutSummary] {
			t.Helper()
			page, err := f.service.ListConfigRollouts(ctx, principal, filter)
			if err != nil {
				t.Fatal(err)
			}
			return page
		}

		page := list(f.reader, resource.ConfigRolloutListFilter{Limit: 1})
		if len(page.Items) != 1 || page.Items[0].ID != second.RolloutID || page.NextCursor == "" {
			t.Fatalf("first page = %+v", page)
		}
		next := list(f.reader, resource.ConfigRolloutListFilter{Limit: 1, After: page.NextCursor})
		if len(next.Items) != 1 || next.Items[0].ID != first {
			t.Fatalf("second page = %+v", next)
		}

		waiting := list(f.reader, resource.ConfigRolloutListFilter{State: resource.RolloutPendingApproval})
		if len(waiting.Items) != 1 || waiting.NextCursor != "" {
			t.Fatalf("waiting = %+v", waiting)
		}
		got := waiting.Items[0]
		if got.ID != second.RolloutID || got.PlanID != view.PlanID || got.AssignmentID != view.AssignmentID || got.Hosts != 2 ||
			got.Actor.UserID != f.operator.UserID || got.Approval == nil || got.Approval.Decision != "" || got.ExpiresAt.IsZero() {
			t.Fatalf("summary = %+v", got)
		}

		// Another workspace sees none of them, also with this one's cursor.
		stranger := f.reader
		stranger.WorkspaceID++
		for _, filter := range []resource.ConfigRolloutListFilter{{}, {After: page.NextCursor}, {WorkspaceID: f.reader.WorkspaceID}} {
			if other := list(stranger, filter); len(other.Items) != 0 {
				t.Fatalf("another workspace read %+v", other.Items)
			}
		}

		for _, filter := range []resource.ConfigRolloutListFilter{{State: "held"}, {After: "not a cursor"}} {
			if _, err := f.service.ListConfigRollouts(ctx, f.reader, filter); !errors.Is(err, resource.ErrInvalidResource) {
				t.Errorf("filter %+v: %v", filter, err)
			}
		}
		nobody := f.reader
		nobody.Role = ""
		if _, err := f.service.ListConfigRollouts(ctx, nobody, resource.ConfigRolloutListFilter{}); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("no role: %v", err)
		}
	})
}
