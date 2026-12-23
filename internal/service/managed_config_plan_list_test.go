package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestListConfigPlans(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		approvalHosts(t, f, 2)
		one := assign(t, f, "one", domain.TargetRule{All: true}, "issue", "motd")
		assign(t, f, "two", domain.TargetRule{All: true}, "other")
		answer := func(resource.ID) []configv1.ItemResult {
			return []configv1.ItemResult{drifted("issue"), drifted("motd")}
		}
		applied := observedPlan(t, f, "one", answer)
		later := observedPlan(t, f, "one", answer)
		elsewhere := observedPlan(t, f, "two", func(resource.ID) []configv1.ItemResult { return []configv1.ItemResult{drifted("other")} })
		if _, err := f.service.ApplyConfigPlan(ctx, f.operator, applied.ID, applied.Hash); err != nil {
			t.Fatal(err)
		}

		list := func(principal domain.Principal, filter resource.ConfigPlanListFilter) *resource.Page[resource.ConfigPlanSummary] {
			t.Helper()
			page, err := f.service.ListConfigPlans(ctx, principal, filter)
			if err != nil {
				t.Fatal(err)
			}
			return page
		}

		// Pages hold every plan once.
		seen := map[resource.ID]resource.ConfigPlanSummary{}
		cursor := ""
		for pages := 0; ; pages++ {
			page := list(f.reader, resource.ConfigPlanListFilter{Limit: 1, After: cursor})
			for _, item := range page.Items {
				if _, again := seen[item.ID]; again {
					t.Fatalf("plan %s listed twice", item.ID)
				}
				seen[item.ID] = item
			}
			if cursor = page.NextCursor; cursor == "" {
				break
			}
			if pages > 5 {
				t.Fatal("the cursor does not end")
			}
		}
		if len(seen) != 3 {
			t.Fatalf("listed %d plans, want 3", len(seen))
		}
		got := seen[applied.ID]
		if got.AssignmentID != one.ID || got.Items != 2 || got.Hosts != 2 || got.Revision != applied.Revision || !got.Applied ||
			got.CreatedBy.UserID != f.operator.UserID || seen[later.ID].Applied || seen[elsewhere.ID].AssignmentID == one.ID {
			t.Fatalf("summaries = %+v", seen)
		}

		only := list(f.reader, resource.ConfigPlanListFilter{AssignmentID: one.ID})
		if len(only.Items) != 2 || only.NextCursor != "" {
			t.Fatalf("one assignment = %+v", only)
		}
		// A summary shows nothing a plan hides from the reader: no Host, item or change.
		shown, err := json.Marshal(only)
		if err != nil || strings.Contains(string(shown), "changes") || strings.Contains(string(shown), "fingerprint") ||
			strings.Contains(string(shown), "hostId") {
			t.Errorf("the list shows plan content: %s, %v", shown, err)
		}

		// Another workspace sees none of them, also with this one's cursor.
		stranger := f.reader
		stranger.WorkspaceID++
		first := list(f.reader, resource.ConfigPlanListFilter{Limit: 1})
		for _, filter := range []resource.ConfigPlanListFilter{{}, {AssignmentID: one.ID}, {After: first.NextCursor}} {
			if other := list(stranger, filter); len(other.Items) != 0 {
				t.Fatalf("another workspace read %+v", other.Items)
			}
		}

		for _, filter := range []resource.ConfigPlanListFilter{{After: "not a cursor"}, {AssignmentID: "not an ID"}} {
			if _, err := f.service.ListConfigPlans(ctx, f.reader, filter); !errors.Is(err, resource.ErrInvalidResource) {
				t.Errorf("filter %+v: %v", filter, err)
			}
		}
		nobody := f.reader
		nobody.Role = ""
		if _, err := f.service.ListConfigPlans(ctx, nobody, resource.ConfigPlanListFilter{}); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("no role: %v", err)
		}
	})
}
