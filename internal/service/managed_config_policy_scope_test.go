package service

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func scopedPolicy(scope string) []byte {
	return []byte(scope + "rules:\n  - {id: targets, check: max_targets, limit: 1}\n")
}

func TestConfigPolicyScope(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 2) // web-a, web-b, in the default environment
		prod := &domain.Environment{WorkspaceID: f.owner.WorkspaceID, Name: "prod"}
		if err := f.stores.Environments.CreateEnvironment(ctx, prod); err != nil {
			t.Fatal(err)
		}
		prodID := strconv.Itoa(prod.ID)

		// Names, in any case, are stored as IDs.
		named, err := s.CreateConfigPolicy(ctx, f.owner, "named", scopedPolicy("scope: {hosts: [WEB-A], environments: [Prod]}\n"))
		if err != nil {
			t.Fatal(err)
		}
		revision, err := s.GetConfigPolicyRevision(ctx, f.reader, "named", 1)
		if err != nil {
			t.Fatal(err)
		}
		want := `"scope":{"environments":["` + prodID + `"],"hosts":["` + string(hosts[0]) + `"]}`
		if !strings.Contains(string(revision.Document), want) {
			t.Fatalf("stored = %s, want %s", revision.Document, want)
		}

		// What does not exist, or is named twice, is refused on write.
		for name, scope := range map[string]string{
			"unknown host":        "scope: {hosts: [nope]}\n",
			"unknown environment": "scope: {environments: [nope]}\n",
			"a host twice":        "scope: {hosts: [web-a, " + string(hosts[0]) + "]}\n",
			"environment twice":   "scope: {environments: [prod, '" + prodID + "']}\n",
		} {
			if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, named.ID, 1, scopedPolicy(scope)); !errors.Is(err, domain.ErrInvalidInput) {
				t.Errorf("%s = %v", name, err)
			}
		}
		// A caller who may not write learns nothing about what exists.
		if _, err := s.CreateConfigPolicy(ctx, f.operator, "probe", scopedPolicy("scope: {hosts: [nope]}\n")); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Errorf("operator = %v", err)
		}

		// A plan is evaluated only against the policies that cover a planned
		// Host; one without a scope covers them all.
		for name, scope := range map[string]string{
			"everywhere": "",
			"elsewhere":  "scope: {environments: [prod]}\n",
			"by-env":     "scope: {environments: [" + domain.DefaultEnvironmentName + "]}\n",
		} {
			if _, err := s.CreateConfigPolicy(ctx, f.owner, name, scopedPolicy(scope)); err != nil {
				t.Fatal(name, err)
			}
		}
		assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		plan, err := s.PlanConfigAssignment(ctx, f.operator, "motd")
		if err != nil {
			t.Fatal(err)
		}
		var evaluated []string
		for _, p := range plan.ConfigPolicies.Policies {
			evaluated = append(evaluated, p.Name)
		}
		slices.Sort(evaluated)
		if !slices.Equal(evaluated, []string{"by-env", "everywhere", "named"}) || plan.ConfigPolicies.TotalViolations != 3 {
			t.Fatalf("evaluated = %v, violations %+v", evaluated, plan.ConfigPolicies.Violations)
		}

		// The scope holds the Host's ID, so a new revision naming only the other
		// Host moves with it, not with the name.
		if _, err := s.PublishConfigPolicyRevision(ctx, f.owner, named.ID, 1,
			scopedPolicy("scope: {hosts: ["+string(hosts[1])+"]}\n")); err != nil {
			t.Fatal(err)
		}
		latest, err := s.GetConfigPolicyRevision(ctx, f.reader, "named", 2)
		if err != nil || !latest.Covers([]resource.Host{{Metadata: resource.HostMetadata{ID: hosts[1]}}}) ||
			latest.Covers([]resource.Host{{Metadata: resource.HostMetadata{ID: hosts[0]}}}) {
			t.Fatalf("latest = %+v, %v", latest, err)
		}
	})
}
