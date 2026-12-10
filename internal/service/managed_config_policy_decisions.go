package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Enforcement of Config Policies (ADR-092). It reads the latest revisions when
// a change is about to be made, never the result stored with the plan, and
// fails closed: any error means nothing is sent.

// enforceConfigPolicies decides whether the Hosts may be changed. If an
// enforcing revision blocks one, it records the decision and returns
// ErrConfigPolicyBlocked. Otherwise it returns the decision for the caller to
// store in the transaction of the change, nil when no enforcing revision covers
// any of the Hosts.
func (s *ManagedResourceService) enforceConfigPolicies(ctx context.Context, path string, principal domain.Principal, plan *resource.ConfigPlan,
	assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration, hostIDs []resource.ID) (*resource.ConfigPolicyDecision, error) {
	if s.configPolicies == nil {
		return nil, nil
	}
	// A workspace has at most MaxConfigPolicies, which fit one page.
	policies, err := s.configPolicies.ListConfigPolicies(ctx, assignment.WorkspaceID, "", resource.MaxConfigPolicies)
	if err != nil {
		return nil, err
	}
	var enforcing []*resource.ConfigPolicyRevision
	var owners []*resource.ConfigPolicy
	for i := range policies {
		revision, err := s.configPolicies.GetConfigPolicyRevision(ctx, assignment.WorkspaceID, policies[i].ID, policies[i].LatestRevision)
		if errors.Is(err, resource.ErrConfigPolicyRevisionNotFound) {
			continue // deleted since it was listed
		}
		if err != nil {
			return nil, err
		}
		if revision.Mode == resource.ConfigPolicyEnforce {
			enforcing, owners = append(enforcing, revision), append(owners, &policies[i])
		}
	}
	if len(enforcing) == 0 {
		return nil, nil
	}
	hosts := make([]resource.Host, 0, len(hostIDs))
	for _, id := range hostIDs {
		host, err := s.hosts.GetHost(ctx, assignment.WorkspaceID, id)
		if err != nil {
			return nil, err
		}
		hosts = append(hosts, *host)
	}
	actor := resource.ActorRef{UserID: principal.UserID, APITokenID: principal.APITokenID}
	decision, err := resource.NewConfigPolicyDecision(path, plan, actor, hosts, time.Now())
	if err != nil {
		return nil, err
	}
	for i, revision := range enforcing {
		decision.Enforce(owners[i], revision, parsed.Document.Items, assignment.ConfigAssignmentSpec)
	}
	switch {
	case len(decision.Policies) == 0:
		return nil, nil
	case decision.Outcome == resource.ConfigPolicyAllowed:
		return decision, nil
	}
	if err := s.configPolicies.RecordConfigPolicyDecision(ctx, decision); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %d of %d hosts: %s", resource.ErrConfigPolicyBlocked, decision.BlockedHosts(), len(decision.Hosts), decision.BrokenRules())
}
