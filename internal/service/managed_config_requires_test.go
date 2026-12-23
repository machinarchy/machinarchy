package service

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// requiresDocument holds three files: b after a, c after a and b.
const requiresDocument = `apiVersion: machinarchy.io/config/v1
items:
  - id: a
    type: file
    spec: {path: /etc/a, content: x}
  - id: b
    type: file
    spec: {path: /etc/b, content: x}
    requires: [a]
  - id: c
    type: file
    spec: {path: /etc/c, content: x}
    requires: [a, b]
`

func requiresOf(items []configv1.TaskItem) map[string][]string {
	out := map[string][]string{}
	for _, item := range items {
		out[item.ID] = item.Requires
	}
	return out
}

// TestConfigRequires follows ADR-084 through plan and apply: the observation
// carries every edge, the apply only the edges between the items it changes,
// and a skipped item is shown with what blocked it.
func TestConfigRequires(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		approvalHosts(t, f, 1)
		created, err := s.CreateConfiguration(ctx, f.operator, "deps", []byte(requiresDocument), nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		spec := detect(created.ID, 1, 10)
		spec.Targets = domain.TargetRule{All: true}
		if _, err := s.CreateConfigAssignment(ctx, f.operator, "deps", spec, ""); err != nil {
			t.Fatal(err)
		}

		pending, err := s.PlanConfigAssignment(ctx, f.operator, "deps")
		if err != nil {
			t.Fatal(err)
		}
		observed := planInput(t, f, pending.Hosts[0].OperationID)
		if got := requiresOf(observed.Items); !slices.Equal(got["a"], nil) || !slices.Equal(got["b"], []string{"a"}) || !slices.Equal(got["c"], []string{"a", "b"}) {
			t.Fatalf("observe input requires = %v", got)
		}
		finishObserve(t, f, pending.Hosts[0].OperationID, answerWith(compliant("a"), drifted("b"), drifted("c")))
		plan, err := s.GetConfigPlan(ctx, f.operator, pending.ID)
		if err != nil || plan.State != ConfigPlanComplete {
			t.Fatalf("plan = %+v, %v", plan, err)
		}
		if items := plan.Hosts[0].Items; len(items) != 3 || items[0].Requires != nil || !slices.Equal(items[1].Requires, []string{"a"}) || !slices.Equal(items[2].Requires, []string{"a", "b"}) {
			t.Fatalf("plan items = %+v", items)
		}
		// Only a drifted item names its dependents, and a reader sees them too.
		read2, err := s.GetConfigPlan(ctx, f.reader, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, view := range []*ConfigPlanView{plan, read2} {
			items := view.Hosts[0].Items
			if items[0].Dependents != nil || !slices.Equal(items[1].Dependents, []string{"c"}) || items[2].Dependents != nil {
				t.Fatalf("plan dependents = %+v", items)
			}
		}
		// The hash does not cover them, so it is the one the plan had before.
		stored, err := s.configReader.configurations.GetConfigPlan(ctx, f.operator.WorkspaceID, plan.ID)
		if err != nil {
			t.Fatal(err)
		}
		without := slices.Clone(plan.Hosts)
		without[0].Items = slices.Clone(without[0].Items)
		for i := range without[0].Items {
			without[0].Items[i].Dependents = nil
		}
		if hash, err := configPlanHash(stored, without); err != nil || hash != plan.Hash {
			t.Fatalf("hash without dependents = %q, %v; want %q", hash, err, plan.Hash)
		}

		// The compliant item is satisfied at plan time and is not sent again.
		applied, err := applyConfig(t, f, f.operator, plan.ID, plan.Hash)
		if err != nil || len(applied) != 1 {
			t.Fatalf("applied = %v, %v", applied, err)
		}
		input := applyInput(t, f, applied[0].ID)
		if got := requiresOf(input.Items); len(got) != 2 || len(got["b"]) != 0 || !slices.Equal(got["c"], []string{"b"}) {
			t.Fatalf("apply input requires = %v", got)
		}

		// b fails, so c is skipped; the target fails because of b.
		failed := configv1.ItemResult{ID: "b", Type: configv1.TypeFile, Status: configv1.StatusFailed, Error: &configv1.ItemError{Class: configv1.ClassIOError}}
		skipped := configv1.ItemResult{ID: "c", Type: configv1.TypeFile, Status: configv1.StatusSkipped,
			Error: &configv1.ItemError{Class: configv1.ClassDependencyFailed}, BlockedBy: []string{"b"}}
		output, _ := json.Marshal(configv1.TaskOutput{Items: []configv1.ItemResult{failed, skipped}})
		finishObserve(t, f, applied[0].ID, func(resource.ID) (resource.TargetState, resource.TargetResult) {
			return resource.TargetFailed, resource.TargetResult{Output: string(output), ErrorClass: resource.ErrorClassItemsFailed}
		})
		read, err := s.GetConfigApply(ctx, f.operator, plan.ID)
		if err != nil || read.State != ConfigApplyComplete || len(read.Hosts) != 1 {
			t.Fatalf("read = %+v, %v", read, err)
		}
		host := read.Hosts[0]
		if host.State != ConfigHostApplied || len(host.Items) != 2 || host.Items[0].Status != configv1.StatusFailed ||
			host.Items[1].Status != configv1.StatusSkipped || !slices.Equal(host.Items[1].BlockedBy, []string{"b"}) ||
			host.Items[1].Error == nil || host.Items[1].Error.Class != configv1.ClassDependencyFailed {
			t.Fatalf("host = %+v", host)
		}
		// A reader without runs:execute sees the class and the blockers.
		redacted, err := s.GetConfigApply(ctx, f.reader, plan.ID)
		if err != nil || !slices.Equal(redacted.Hosts[0].Items[1].BlockedBy, []string{"b"}) {
			t.Fatalf("reader = %+v, %v", redacted, err)
		}
	})
}

func TestSetPlanDependents(t *testing.T) {
	t.Parallel()
	item := func(id string, status configv1.Status, requires ...string) ConfigPlanItemView {
		return ConfigPlanItemView{ID: id, Status: status, Requires: requires}
	}
	// e is in conflict, so it is no dependent and f does not reach a through it.
	conflicted := item("e", configv1.StatusNotRun, "a")
	conflicted.Conflicts = []resource.ConfigPlanConflict{{ItemID: "e"}}
	items := []ConfigPlanItemView{
		// c comes before b, which it requires: the result is in plan order.
		item("a", configv1.StatusDrifted),
		item("c", configv1.StatusCompliant, "b"),
		item("b", configv1.StatusCompliant, "a"),
		item("d", configv1.StatusDrifted),
		conflicted,
		item("f", configv1.StatusCompliant, "e"),
		// g is reached from a twice.
		item("g", configv1.StatusDrifted, "a", "c"),
	}
	setPlanDependents(items)
	want := map[string][]string{"a": {"c", "b", "g"}}
	for _, got := range items {
		if !slices.Equal(got.Dependents, want[got.ID]) {
			t.Errorf("dependents of %s = %v, want %v", got.ID, got.Dependents, want[got.ID])
		}
	}
}
