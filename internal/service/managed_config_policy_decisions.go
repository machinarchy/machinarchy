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

// ListConfigPolicyDecisions returns the kept decisions about an assignment,
// given by ID or name, newest first. It needs inventory:read (ADR-092 §5).
func (s *ManagedResourceService) ListConfigPolicyDecisions(ctx context.Context, principal domain.Principal, ref string) ([]resource.ConfigPolicyDecision, error) {
	if err := s.authorizeConfigPolicyRead(principal); err != nil {
		return nil, err
	}
	if s.configurations == nil {
		return nil, errNoConfigurations
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	return s.configPolicies.ListConfigPolicyDecisions(ctx, principal.WorkspaceID, assignment.ID, resource.MaxConfigPolicyDecisions)
}

// enforceConfigPolicies decides whether the Hosts may be changed. If an
// enforcing revision blocks one, it records the decision and returns
// ErrConfigPolicyBlocked. Otherwise it returns the decision for the caller to
// store in the transaction of the change, nil when no enforcing revision covers
// any of the Hosts.
func (s *ManagedResourceService) enforceConfigPolicies(ctx context.Context, path string, principal domain.Principal, plan *resource.ConfigPlan,
	assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration, hostIDs []resource.ID) (*resource.ConfigPolicyDecision, error) {
	decision, err := s.decideConfigPolicies(ctx, path, principal, plan, assignment, parsed, hostIDs)
	if err != nil || decision == nil || decision.Outcome == resource.ConfigPolicyAllowed {
		return decision, err
	}
	if err := s.configPolicies.RecordConfigPolicyDecision(ctx, decision); err != nil {
		return nil, err
	}
	return nil, fmt.Errorf("%w: %d of %d hosts: %s", resource.ErrConfigPolicyBlocked, decision.BlockedHosts(), len(decision.Hosts), decision.BrokenRules())
}

// decideConfigPolicies is what the enforcing revisions say about the Hosts, nil
// when none covers any of them. It records nothing.
func (s *ManagedResourceService) decideConfigPolicies(ctx context.Context, path string, principal domain.Principal, plan *resource.ConfigPlan,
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
		decision.Enforce(owners[i], revision, parsed.Document.Items, parsed.Review, assignment.ConfigAssignmentSpec)
	}
	if len(decision.Policies) == 0 {
		return nil, nil
	}
	return decision, nil
}

// skipBlockedHosts decides for the paths on which the controller chooses the
// Hosts itself, so that only the blocked ones are left out (ADR-092 §3). A
// decision that blocks is recorded here; one that allows is returned for the
// caller to store with the change. A Host that is gone is left to the change.
func (s *ManagedResourceService) skipBlockedHosts(ctx context.Context, path string, principal domain.Principal, plan *resource.ConfigPlan,
	assignment *resource.ConfigAssignment, parsed *resource.ParsedConfiguration, hostIDs []resource.ID) (blocked []resource.ID,
	allowed *resource.ConfigPolicyDecision, reason string, err error) {
	if s.configPolicies == nil {
		return nil, nil, "", nil
	}
	present, err := s.presentHosts(ctx, assignment.WorkspaceID, hostIDs)
	if err != nil {
		return nil, nil, "", err
	}
	decision, err := s.decideConfigPolicies(ctx, path, principal, plan, assignment, parsed, present)
	if err != nil || decision == nil || decision.Outcome == resource.ConfigPolicyAllowed {
		return nil, decision, "", err
	}
	if err := s.configPolicies.RecordConfigPolicyDecision(ctx, decision); err != nil {
		return nil, nil, "", err
	}
	for _, id := range present {
		if decision.Blocks(id) {
			blocked = append(blocked, id)
		}
	}
	return blocked, nil, fmt.Sprintf("a config policy blocks %d Host(s): %s", len(blocked), decision.BrokenRules()), nil
}

// presentHosts leaves out the Hosts that are gone.
func (s *ManagedResourceService) presentHosts(ctx context.Context, workspaceID int, hostIDs []resource.ID) ([]resource.ID, error) {
	present := make([]resource.ID, 0, len(hostIDs))
	for _, id := range hostIDs {
		_, err := s.hosts.GetHost(ctx, workspaceID, id)
		if errors.Is(err, resource.ErrHostNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		present = append(present, id)
	}
	return present, nil
}

// enforceRolloutPolicies refuses to let a rollout go on while an enforcing
// Config Policy blocks a Host it has yet to release. A Host that is gone is
// left to the release. Nothing is sent here, so an allowed decision is not
// stored.
func (s *ManagedResourceService) enforceRolloutPolicies(ctx context.Context, path string, principal domain.Principal,
	rollout *resource.ConfigRollout) error {
	plan, err := s.configurations.GetConfigPlan(ctx, rollout.WorkspaceID, rollout.PlanID)
	if err != nil {
		return err
	}
	assignment, err := s.plannedAssignment(ctx, plan)
	if err != nil {
		return err
	}
	parsed, err := s.parsedRevision(ctx, rollout.WorkspaceID, assignment)
	if err != nil {
		return err
	}
	var pending []resource.ID
	for _, host := range rollout.Hosts {
		if host.State == resource.RolloutHostPending {
			pending = append(pending, host.Target.HostID)
		}
	}
	if pending, err = s.presentHosts(ctx, rollout.WorkspaceID, pending); err != nil {
		return err
	}
	_, err = s.enforceConfigPolicies(ctx, path, principal, plan, assignment, parsed, pending)
	return err
}

// enforceWorkflowStart refuses a new run if an enforcing Config Policy blocks a
// Host one of its apply steps would change, whatever the step's condition. An
// allowed decision is stored when the step starts.
func (s *ManagedResourceService) enforceWorkflowStart(ctx context.Context, principal domain.Principal, run *resource.WorkflowRun) error {
	for _, planned := range run.Plans {
		var ids []resource.ID
		for _, host := range run.Hosts {
			if len(planned.Changes[host.Target.HostID]) > 0 {
				ids = append(ids, host.Target.HostID)
			}
		}
		if !planned.Apply || len(ids) == 0 {
			continue
		}
		plan, err := s.configurations.GetConfigPlan(ctx, run.WorkspaceID, planned.PlanID)
		if err != nil {
			return err
		}
		assignment, err := s.plannedAssignment(ctx, plan)
		if err != nil {
			return err
		}
		parsed, err := s.parsedRevision(ctx, run.WorkspaceID, assignment)
		if err != nil {
			return err
		}
		if _, err := s.enforceConfigPolicies(ctx, resource.ConfigPolicyPathWorkflowStart, principal, plan, assignment, parsed, ids); err != nil {
			return err
		}
	}
	return nil
}
