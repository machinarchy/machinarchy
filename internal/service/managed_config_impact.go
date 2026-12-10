package service

import (
	"cmp"
	"context"
	"slices"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Impact of a plan (ADR-091 §3–§5): the declared Host Relationships that lead to
// a Host the plan may change. Computed on read and only shown: only the plan
// views read it, never apply, rollouts, workflows or enforce mode.

// Bounds of the impact section (ADR-091 §5).
const (
	maxImpactDistance = 5
	maxImpactEntries  = 100
)

// ConfigPlanImpactView is the impact section of a plan.
type ConfigPlanImpactView struct {
	Relationships []ConfigPlanImpactEntry `json:"relationships"`
	// Truncated says that the distance or entry limit left something out.
	Truncated bool `json:"truncated"`
}

// ConfigPlanImpactEntry says that From depends on To. Distance is 1 when To is a
// Host of the plan.
type ConfigPlanImpactEntry struct {
	ID       resource.ID         `json:"id"`
	From     ConfigPlanImpactEnd `json:"from"`
	To       ConfigPlanImpactEnd `json:"to"`
	Distance int                 `json:"distance"`
}

// ConfigPlanImpactEnd is one end with the Host's current name.
type ConfigPlanImpactEnd struct {
	HostID  resource.ID `json:"hostId"`
	Name    string      `json:"name"`
	Service string      `json:"service,omitempty"`
}

// configPlanImpact returns nil when the store keeps no Host Relationships. A
// read that fails fails the plan view, so that a missing section is never taken
// for an empty one.
func (s *ManagedResourceService) configPlanImpact(ctx context.Context, plan *resource.ConfigPlan,
	hosts []ConfigPlanHostView) (*ConfigPlanImpactView, error) {
	if s.relationships == nil {
		return nil, nil
	}
	var all []resource.HostRelationship
	for after := resource.ID(""); ; {
		page, err := s.relationships.ListHostRelationships(ctx, plan.WorkspaceID, "", after, resource.MaxPageSize)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)
		if len(page) < resource.MaxPageSize {
			break
		}
		after = page[len(page)-1].ID
	}
	var touched []resource.ID
	for i := range hosts {
		if hostTouched(plan, hosts[i]) {
			touched = append(touched, hosts[i].HostID)
		}
	}
	reached, truncated := impactedRelationships(all, touched)
	view := &ConfigPlanImpactView{Relationships: []ConfigPlanImpactEntry{}, Truncated: truncated}
	if len(reached) == 0 {
		return view, nil
	}
	var lookup []string
	for _, r := range reached {
		lookup = append(lookup, string(r.From.HostID), string(r.To.HostID))
	}
	slices.Sort(lookup)
	// At most two Hosts per entry, which fit one page.
	found, err := s.hosts.ListHosts(ctx, resource.HostListFilter{WorkspaceID: plan.WorkspaceID, Lookup: slices.Compact(lookup), Limit: resource.MaxPageSize})
	if err != nil {
		return nil, err
	}
	names := make(map[resource.ID]string, len(found))
	for _, host := range found {
		names[host.Metadata.ID] = host.Metadata.Name
	}
	end := func(e resource.HostRelationshipEnd) ConfigPlanImpactEnd {
		return ConfigPlanImpactEnd{HostID: e.HostID, Name: names[e.HostID], Service: e.Service}
	}
	for _, r := range reached {
		// A Host deleted since the relationships were read contributes nothing.
		if names[r.From.HostID] == "" || names[r.To.HostID] == "" {
			continue
		}
		view.Relationships = append(view.Relationships, ConfigPlanImpactEntry{ID: r.ID, From: end(r.From), To: end(r.To), Distance: r.distance})
	}
	return view, nil
}

// hostTouched is false only when the plan observed every item of the Host as
// compliant.
func hostTouched(plan *resource.ConfigPlan, host ConfigPlanHostView) bool {
	return host.State != ConfigHostObserved || len(host.Items) != len(plan.Items) ||
		slices.ContainsFunc(host.Items, func(item ConfigPlanItemView) bool { return item.Status != configv1.StatusCompliant })
}

type impactedRelationship struct {
	resource.HostRelationship
	distance int
}

// impactedRelationships follows Hosts, not services: first every relationship
// whose To is a touched Host, then every one whose To is the From Host of one
// already listed. Each Host is visited once, so cycles end. Entries are ordered
// by distance, then ID.
func impactedRelationships(all []resource.HostRelationship, touched []resource.ID) (found []impactedRelationship, truncated bool) {
	dependingOn := map[resource.ID][]resource.HostRelationship{}
	for _, r := range all {
		dependingOn[r.To.HostID] = append(dependingOn[r.To.HostID], r)
	}
	visited := map[resource.ID]bool{}
	var frontier []resource.ID
	visit := func(id resource.ID) {
		if !visited[id] {
			visited[id] = true
			frontier = append(frontier, id)
		}
	}
	for _, id := range touched {
		visit(id)
	}
	for distance := 1; len(frontier) > 0; distance++ {
		var level []resource.HostRelationship
		for _, id := range frontier {
			level = append(level, dependingOn[id]...)
		}
		if len(level) == 0 {
			break
		}
		if distance > maxImpactDistance {
			return found, true
		}
		slices.SortFunc(level, func(a, b resource.HostRelationship) int { return cmp.Compare(a.ID, b.ID) })
		frontier = nil
		for _, r := range level {
			if len(found) == maxImpactEntries {
				return found, true
			}
			found = append(found, impactedRelationship{r, distance})
			visit(r.From.HostID)
		}
	}
	return found, false
}
