package service

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func hasReason(entry ExplainEntry, source, itemID, class string) bool {
	return slices.ContainsFunc(entry.Reasons, func(r ExplainReason) bool {
		return r.Source == source && r.ItemID == itemID && r.Class == class
	})
}

func TestExplain(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		s.auditTrail = f.stores.Audit
		hosts := approvalHosts(t, f, 2)
		assignment := assign(t, f, "motd", domain.TargetRule{All: true}, "issue", "motd")

		// Matched but never planned: that is the whole explanation.
		view, err := s.ExplainHost(ctx, f.reader, hosts[0])
		if err != nil || len(view.Entries) != 1 {
			t.Fatalf("before a plan = %+v, %v", view, err)
		}
		if e := view.Entries[0]; !e.Matched || len(e.Items) != 2 || !e.TextHidden || len(e.Desired) != 0 || e.LastPlan != nil || e.LastApply != nil ||
			e.Revision.Number != 1 || e.Revision.CreatedBy != f.operator.UserID || !hasReason(e, ExplainFromPlan, "", ExplainNotPlanned) {
			t.Fatalf("before a plan = %+v", e)
		}

		plan := observedPlan(t, f, "motd", func(resource.ID) []configv1.ItemResult {
			return []configv1.ItemResult{drifted("issue"), drifted("motd")}
		})
		applied, err := s.ApplyConfigPlan(ctx, f.operator, plan.ID, plan.Hash)
		if err != nil {
			t.Fatal(err)
		}
		failed := configv1.ItemResult{ID: "motd", Type: configv1.TypeFile, Status: configv1.StatusFailed,
			Error: &configv1.ItemError{Class: configv1.ClassStalePlan, Message: "changed since"}}
		changed := configv1.ItemResult{ID: "issue", Type: configv1.TypeFile, Status: configv1.StatusChanged, HostMayHaveChanged: true,
			Changes: []configv1.Change{{Property: "mode", From: "0600", To: "0644"}}}
		finishObserve(t, f, applied.Hosts[0].OperationID, func(id resource.ID) (resource.TargetState, resource.TargetResult) {
			if id == hosts[1] {
				return resource.TargetCancelled, resource.TargetResult{ErrorClass: "cancelled"}
			}
			output, _ := json.Marshal(configv1.TaskOutput{Items: []configv1.ItemResult{changed, failed}})
			return resource.TargetFailed, resource.TargetResult{Output: string(output), ErrorClass: resource.ErrorClassItemsFailed}
		})

		// A failed item says why, which plan and who.
		view, err = s.ExplainHost(ctx, f.owner, hosts[0])
		if err != nil || len(view.Entries) != 1 || !view.AuditIncluded {
			t.Fatalf("explain = %+v, %v", view, err)
		}
		e := view.Entries[0]
		if e.Assignment.ID != assignment.ID || e.LastPlan == nil || e.LastPlan.ID != plan.ID || len(e.LastPlan.Host.Items) != 2 ||
			e.LastApply == nil || e.LastApply.PlanID != plan.ID || e.LastApply.CreatedBy.UserID != f.operator.UserID ||
			!hasReason(e, ExplainFromApply, "motd", string(configv1.ClassStalePlan)) {
			t.Fatalf("failed item = %+v", e)
		}
		if !slices.ContainsFunc(e.Assignment.Events, func(event domain.AuditEvent) bool { return event.Action == domain.AuditConfigAssignmentApplied }) {
			t.Errorf("events = %+v", e.Assignment.Events)
		}
		for _, event := range e.Assignment.Events {
			if event.TargetID != string(assignment.ID) {
				t.Errorf("an event of another target: %+v", event)
			}
		}

		// A Host whose task failed as a whole says so.
		view, err = s.ExplainHost(ctx, f.operator, hosts[1])
		if err != nil || len(view.Entries) != 1 || !hasReason(view.Entries[0], ExplainFromApply, "", "cancelled") {
			t.Fatalf("cancelled host = %+v, %v", view, err)
		}

		// Only owners see audit events; readers see classes, not changes or messages.
		for _, principal := range []domain.Principal{f.operator, f.reader} {
			view, err = s.ExplainHost(ctx, principal, hosts[0])
			if err != nil || view.AuditIncluded || len(view.Entries[0].Assignment.Events) != 0 {
				t.Errorf("%s sees audit events: %+v, %v", principal.Role, view, err)
			}
		}
		token := f.owner
		token.APITokenID = 7
		if view, err = s.ExplainHost(ctx, token, hosts[0]); err != nil || view.AuditIncluded {
			t.Errorf("an API token sees audit events: %+v, %v", view, err)
		}
		view, err = s.ExplainHost(ctx, f.reader, hosts[0])
		if err != nil {
			t.Fatal(err)
		}
		if shown, err := json.Marshal(view); err != nil || strings.Contains(string(shown), "changed since") || strings.Contains(string(shown), `"from":"0600"`) ||
			strings.Contains(string(shown), "fingerprint") || !strings.Contains(string(shown), string(configv1.ClassStalePlan)) {
			t.Errorf("reader sees %s, %v", shown, err)
		}

		// One item across its Hosts.
		item, err := s.ExplainConfigItem(ctx, f.operator, "motd", "issue")
		if err != nil || len(item.Entries) != 2 {
			t.Fatalf("item = %+v, %v", item, err)
		}
		for _, e := range item.Entries {
			if len(e.Desired) != 1 || e.Desired[0].ID != "issue" || e.LastPlan == nil || len(e.LastPlan.Host.Items) != 1 {
				t.Errorf("item entry = %+v", e)
			}
			if slices.ContainsFunc(e.Reasons, func(r ExplainReason) bool { return r.ItemID == "motd" }) {
				t.Errorf("another item's reason: %+v", e.Reasons)
			}
		}

		if _, err := s.ExplainConfigItem(ctx, f.operator, "motd", "nothing"); !errors.Is(err, resource.ErrConfigItemNotFound) {
			t.Errorf("unknown item = %v", err)
		}
		if _, err := s.ExplainHost(ctx, domain.Principal{}, hosts[0]); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("nobody = %v", err)
		}
		elsewhere := f.owner
		elsewhere.WorkspaceID++
		if _, err := s.ExplainHost(ctx, elsewhere, hosts[0]); !errors.Is(err, resource.ErrHostNotFound) {
			t.Errorf("other workspace = %v", err)
		}
		if _, err := s.ExplainConfigItem(ctx, elsewhere, "motd", "issue"); !errors.Is(err, resource.ErrConfigAssignmentNotFound) {
			t.Errorf("other workspace item = %v", err)
		}
	})
}
