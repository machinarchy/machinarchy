package service

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestImpactedRelationships(t *testing.T) {
	t.Parallel()
	rel := func(id, from, to string) resource.HostRelationship {
		return resource.HostRelationship{ID: resource.ID(id), From: resource.HostRelationshipEnd{HostID: resource.ID(from)},
			To: resource.HostRelationshipEnd{HostID: resource.ID(to)}}
	}
	listed := func(found []impactedRelationship) []string {
		out := []string{}
		for _, r := range found {
			out = append(out, fmt.Sprintf("%s@%d", r.ID, r.distance))
		}
		return out
	}
	// h1..h6 form a chain onto h0.
	var chain []resource.HostRelationship
	for i := 1; i <= 6; i++ {
		chain = append(chain, rel(fmt.Sprintf("r%d", i), fmt.Sprintf("h%d", i), fmt.Sprintf("h%d", i-1)))
	}
	var wide []resource.HostRelationship
	for i := range maxImpactEntries + 1 {
		wide = append(wide, rel(fmt.Sprintf("w%03d", i), fmt.Sprintf("d%d", i), "h0"))
	}
	for name, c := range map[string]struct {
		all       []resource.HostRelationship
		touched   []resource.ID
		want      []string
		truncated bool
	}{
		"nothing touched": {all: chain, want: []string{}},
		"only what depends on a touched Host": {all: []resource.HostRelationship{rel("a", "h0", "db"), rel("b", "web", "h0")},
			touched: []resource.ID{"h0"}, want: []string{"b@1"}},
		"a cycle lists each once, by distance then ID": {
			all:     []resource.HostRelationship{rel("z", "h1", "h0"), rel("a", "h2", "h1"), rel("m", "h0", "h2"), rel("b", "h3", "h0")},
			touched: []resource.ID{"h0"}, want: []string{"b@1", "z@1", "a@2", "m@3"}},
		"two touched Hosts keep the shortest distance": {all: chain[:2], touched: []resource.ID{"h0", "h1"}, want: []string{"r1@1", "r2@1"}},
		"the distance limit": {all: chain, touched: []resource.ID{"h0"},
			want: []string{"r1@1", "r2@2", "r3@3", "r4@4", "r5@5"}, truncated: true},
		"exactly at the distance limit": {all: chain[:5], touched: []resource.ID{"h0"},
			want: []string{"r1@1", "r2@2", "r3@3", "r4@4", "r5@5"}},
	} {
		found, truncated := impactedRelationships(c.all, c.touched)
		if !reflect.DeepEqual(listed(found), c.want) || truncated != c.truncated {
			t.Errorf("%s = %v, %v; want %v, %v", name, listed(found), truncated, c.want, c.truncated)
		}
	}
	for count, truncated := range map[int]bool{maxImpactEntries: false, maxImpactEntries + 1: true} {
		if found, cut := impactedRelationships(wide[:count], []resource.ID{"h0"}); len(found) != maxImpactEntries || cut != truncated {
			t.Errorf("%d relationships = %d, %v", count, len(found), cut)
		}
	}
}

func TestConfigPlanImpact(t *testing.T) {
	t.Parallel()
	onEngines(t, func(t *testing.T, f *managedFixture) {
		ctx := context.Background()
		s := f.service
		hosts := approvalHosts(t, f, 3) // web-a, web-b, web-c
		assign(t, f, "motd", domain.TargetRule{All: true}, "motd")
		// Only web-a differs.
		plan := observedPlan(t, f, "motd", func(id resource.ID) []configv1.ItemResult {
			if id == hosts[0] {
				return []configv1.ItemResult{drifted("motd")}
			}
			return []configv1.ItemResult{compliant("motd")}
		})
		if plan.Impact == nil || plan.Impact.Relationships == nil || len(plan.Impact.Relationships) != 0 || plan.Impact.Truncated {
			t.Fatalf("impact without relationships = %+v", plan.Impact)
		}

		declare := func(from, service, to string) resource.ID {
			t.Helper()
			created, err := s.CreateHostRelationship(ctx, f.operator, HostRelationshipEndSpec{Host: from, Service: service}, HostRelationshipEndSpec{Host: to})
			if err != nil {
				t.Fatal(err)
			}
			return created.ID
		}
		direct := declare("web-b", "shop.service", "web-a")
		indirect := declare("web-c", "", "web-b")
		want := &ConfigPlanImpactView{Relationships: []ConfigPlanImpactEntry{
			{ID: direct, Distance: 1, From: ConfigPlanImpactEnd{HostID: hosts[1], Name: "web-b", Service: "shop.service"},
				To: ConfigPlanImpactEnd{HostID: hosts[0], Name: "web-a"}},
			{ID: indirect, Distance: 2, From: ConfigPlanImpactEnd{HostID: hosts[2], Name: "web-c"},
				To: ConfigPlanImpactEnd{HostID: hosts[1], Name: "web-b"}},
		}}
		// Declared after planning, shown on the next read, to a reader too, and
		// outside the hash.
		for name, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader} {
			read, err := s.GetConfigPlan(ctx, principal, plan.ID)
			if err != nil || !reflect.DeepEqual(read.Impact, want) {
				t.Fatalf("%s impact = %+v, %v", name, read.Impact, err)
			}
			if name == "operator" && read.Hash != plan.Hash {
				t.Fatalf("hash = %q, was %q", read.Hash, plan.Hash)
			}
		}
		if _, err := s.GetConfigPlan(ctx, domain.Principal{}, plan.ID); !errors.Is(err, domain.ErrPermissionDenied) {
			t.Fatalf("without permission = %v", err)
		}
		// The relationships block nothing, and the earlier hash still applies.
		if operations, err := applyConfig(t, f, f.operator, plan.ID, plan.Hash); err != nil || len(operations) != 1 {
			t.Fatalf("apply = %d operations, %v", len(operations), err)
		}

		if err := s.DeleteHostRelationship(ctx, f.operator, direct); err != nil {
			t.Fatal(err)
		}
		if read, err := s.GetConfigPlan(ctx, f.operator, plan.ID); err != nil || len(read.Impact.Relationships) != 0 {
			t.Fatalf("after deleting = %+v, %v", read.Impact, err)
		}
	})
}

func TestHostTouched(t *testing.T) {
	t.Parallel()
	plan := &resource.ConfigPlan{Items: []resource.ConfigPlanItem{{ID: "a"}, {ID: "b"}}}
	ok := ConfigPlanItemView{Status: configv1.StatusCompliant}
	host := func(state string, items ...ConfigPlanItemView) ConfigPlanHostView {
		return ConfigPlanHostView{State: state, Items: items}
	}
	for name, c := range map[string]struct {
		host ConfigPlanHostView
		want bool
	}{
		"all compliant":    {host(ConfigHostObserved, ok, ok), false},
		"drifted":          {host(ConfigHostObserved, ok, ConfigPlanItemView{Status: configv1.StatusDrifted}), true},
		"failed item":      {host(ConfigHostObserved, ok, ConfigPlanItemView{Status: configv1.StatusFailed}), true},
		"item in conflict": {host(ConfigHostObserved, ok, ConfigPlanItemView{Status: configv1.StatusNotRun}), true},
		"results cleared":  {host(ConfigHostObserved), true},
		"pending":          {host(ConfigHostPending), true},
		"not observed":     {host(ConfigHostFailed), true},
	} {
		if got := hostTouched(plan, c.host); got != c.want {
			t.Errorf("%s = %v", name, got)
		}
	}
}
