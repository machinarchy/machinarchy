package service

import (
	"context"
	"errors"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Config Policies at plan time (ADR-089 §3). Violations are shown in the plan.
// The stored result decides nothing: enforcement reads the latest revisions
// when a change is about to be made (ADR-092 §2).

// ConfigPlanPoliciesView is the Config Policy section of a plan.
type ConfigPlanPoliciesView struct {
	// Evaluated is false for a plan made without evaluating Config Policies,
	// which is different from having no violations.
	Evaluated       bool                              `json:"evaluated"`
	Policies        []resource.ConfigPolicyEvaluation `json:"policies"`
	Violations      []resource.ConfigPolicyViolation  `json:"violations"`
	TotalViolations int                               `json:"totalViolations"`
}

// evaluateConfigPolicies checks the latest revision of every Config Policy of
// the workspace whose scope covers a planned Host (ADR-092 §1) against what is
// planned. It returns nil when the store keeps no Config Policies.
func (s *ManagedResourceService) evaluateConfigPolicies(ctx context.Context, assignment *resource.ConfigAssignment,
	parsed *resource.ParsedConfiguration, hosts []resource.Host) (*resource.ConfigPolicyResult, error) {
	if s.configPolicies == nil {
		return nil, nil
	}
	// A workspace has at most MaxConfigPolicies, which fit one page.
	policies, err := s.configPolicies.ListConfigPolicies(ctx, assignment.WorkspaceID, "", resource.MaxConfigPolicies)
	if err != nil {
		return nil, err
	}
	result := resource.NewConfigPolicyResult()
	for i := range policies {
		revision, err := s.configPolicies.GetConfigPolicyRevision(ctx, assignment.WorkspaceID, policies[i].ID, policies[i].LatestRevision)
		if errors.Is(err, resource.ErrConfigPolicyRevisionNotFound) {
			continue // deleted since it was listed
		}
		if err != nil {
			return nil, err
		}
		if !revision.Covers(hosts) {
			continue
		}
		result.Evaluate(&policies[i], revision, parsed.Document.Items, parsed.Review, assignment.ConfigAssignmentSpec)
	}
	return result, nil
}

// shownConfigPlan is the view of a plan a caller reads: configPlanView with the
// Config Policy and impact sections.
func (s *ManagedResourceService) shownConfigPlan(ctx context.Context, plan *resource.ConfigPlan, detailed bool) (*ConfigPlanView, error) {
	view, err := s.configPlanView(ctx, plan, detailed)
	if err != nil {
		return nil, err
	}
	result, err := s.configurations.GetConfigPolicyResult(ctx, plan.WorkspaceID, plan.ID)
	if err != nil {
		return nil, err
	}
	view.ConfigPolicies = &ConfigPlanPoliciesView{Policies: []resource.ConfigPolicyEvaluation{}, Violations: []resource.ConfigPolicyViolation{}}
	if result != nil {
		view.ConfigPolicies = &ConfigPlanPoliciesView{Evaluated: true, Policies: result.Policies,
			Violations: result.Violations, TotalViolations: result.TotalViolations}
	}
	if view.Impact, err = s.configPlanImpact(ctx, plan, view.Hosts); err != nil {
		return nil, err
	}
	return view, nil
}
