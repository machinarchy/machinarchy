package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// Enforce mode (vision F2, ADR-078 §1–§4). When a drift check of an enforce
// assignment completes, the Control Manager applies the items it found
// drifted, as the assignment's last editor and through the ordinary apply path:
// the same Hosts, fingerprints, allow lists and audit as a person's apply.
// Enforcement fails closed. Where the policy asks approval for config.apply,
// for a revision with secret references, or in a protected environment it
// acts as detect and says why. Where the policy asks approval for config.apply
// or a Host is in a protected environment, a standing approval by another owner
// lets it act (managed_config_approval.go). A Host an enforcing Config Policy
// blocks is observed only and uses no attempt (ADR-092 §3).

// ErrNoEnforcement: this server cannot enforce.
var ErrNoEnforcement = fmt.Errorf("%w: this server cannot enforce config assignments", domain.ErrInvalidInput)

// EnforceChecks lists the checks to enforce.
type EnforceChecks interface {
	ListConfigChecksToEnforce(ctx context.Context, workspaceID domain.WorkspaceID, cutoff time.Time, after resource.ID, limit int) ([]resource.ConfigReconciliation, error)
}

// EnforceSource finds the checks to enforce.
func (s *ConfigEnforcementService) EnforceSource() (EnforceChecks, error) {
	if s.enforcements == nil || s.reconciliations == nil || s.configurations == nil || s.identities == nil {
		return nil, ErrNoEnforcement
	}
	return s.enforcements, nil
}

// enforceCalm is how long an item must stay compliant after its last apply
// before its attempts are forgotten, so that drift which keeps returning after
// a successful apply is counted too.
func enforceCalm(interval time.Duration) time.Duration {
	return interval << resource.MaxEnforceAttempts
}

// enforceBackoff is the wait before attempt number attempts+1.
func enforceBackoff(interval time.Duration, attempts int) time.Duration {
	return interval << (attempts - 1)
}

// refuseEnforce says whether the policy would hold an apply of hosts Hosts.
func (s *ConfigEnforcementService) enforceNeedsApproval(hosts int) bool {
	return resource.TaskSpec{Name: agentv1.TaskConfigApply}.NeedsApproval(s.rules.approval, hosts)
}

// EnforceConfigCheck handles one completed check of an enforce assignment. It
// returns nil with no error when there is nothing to do yet (the plan still
// runs) or another replica handled the check. Every check is handled once; the
// attempts it counts are recorded before the apply is requested, so a failure
// can only count too much, never too little.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *ConfigEnforcementService) EnforceConfigCheck(ctx context.Context, check resource.ConfigReconciliation, interval time.Duration, now time.Time) (*resource.EnforceResult, error) {
	if _, err := s.EnforceSource(); err != nil {
		return nil, err
	}
	record := &resource.ConfigEnforcement{ReconciliationID: check.ID, WorkspaceID: check.WorkspaceID, AssignmentID: check.AssignmentID, HandledAt: now.UTC()}
	finish := func(outcome, message string, attempts []resource.ConfigEnforcementAttempt, cleared []resource.ConfigEnforcementKey) (*resource.EnforceResult, error) {
		record.Outcome, record.Message = outcome, message
		if err := s.enforcements.RecordConfigEnforcement(ctx, record, attempts, cleared); err != nil {
			if errors.Is(err, resource.ErrConflict) {
				return nil, nil
			}
			return nil, err
		}
		return &resource.EnforceResult{Outcome: outcome, Message: message}, nil
	}
	skip := func(message string) (*resource.EnforceResult, error) {
		return finish(resource.EnforceSkipped, message, nil, nil)
	}
	hold := func(message string) (*resource.EnforceResult, error) {
		return finish(resource.EnforceHeld, message, nil, nil)
	}

	assignment, err := s.configurations.GetConfigAssignment(ctx, check.WorkspaceID, string(check.AssignmentID))
	if errors.Is(err, resource.ErrConfigAssignmentNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if check.Outcome != resource.ReconcileObserving || check.PlanID == "" {
		return skip("the check was refused")
	}
	if assignment.Mode != resource.ModeEnforce || assignment.ResourceVersion != check.AssignmentVersion {
		return skip("the assignment changed since the check")
	}
	latest, err := s.reconciliations.ListConfigReconciliations(ctx, check.WorkspaceID, check.AssignmentID, 1)
	if err != nil {
		return nil, err
	}
	if len(latest) == 1 && latest[0].ID != check.ID {
		return skip("a later check superseded it")
	}
	plan, err := s.configurations.GetConfigPlan(ctx, check.WorkspaceID, check.PlanID)
	if errors.Is(err, resource.ErrConfigPlanNotFound) {
		return skip("the plan is gone")
	}
	if err != nil {
		return nil, err
	}
	view, err := s.reader.configPlanView(ctx, plan, true)
	if err != nil {
		return nil, err
	}
	switch view.State {
	case ConfigPlanPending:
		return nil, nil
	case ConfigPlanExpired:
		return skip("the plan's results expired")
	}
	parsed, err := s.reader.parsedRevision(ctx, check.WorkspaceID, assignment)
	if errors.Is(err, resource.ErrConfigurationRevisionNotFound) || errors.Is(err, resource.ErrConfigurationNotFound) {
		return skip("the revision is gone")
	}
	if err != nil {
		return nil, err
	}
	if parsed.SHA256 != plan.DocumentSHA256 {
		return skip("the revision is not the planned one")
	}
	// A maintenance window or suppression of the whole assignment: drift is
	// recorded, nothing is applied and no attempt is counted (vision F3).
	whole, suppressedHosts, err := s.activePauses(ctx, assignment, now)
	if err != nil {
		return nil, err
	}
	if whole != nil {
		return hold(pauseText(whole) + "; acting as detect")
	}
	if len(parsed.SecretRefs) > 0 {
		return hold("a revision with secret references is not enforced yet; acting as detect")
	}
	need, err := s.enforceNeed(ctx, assignment)
	if err != nil {
		return nil, err
	}
	approval, _, reason, err := s.standingApproval(ctx, assignment, parsed, need)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return hold(reason)
	}
	standing := approval != nil
	principal, reason, err := s.actors.storedPrincipal(ctx, assignment.UpdatedBy, assignment.UpdatedByTokenID, assignment.WorkspaceID, now)
	if err != nil {
		return nil, err
	}
	if reason != "" {
		return hold("the assignment's last editor can no longer run it: " + reason)
	}

	stored, err := s.enforcements.ListConfigEnforcementAttempts(ctx, check.WorkspaceID, check.AssignmentID)
	if err != nil {
		return nil, err
	}
	changes, attempts, cleared := s.enforcementDecision(view, parsed, assignment, stored, check.StartedAt, interval)
	// Hosts under a suppression are observed only; they use no attempt.
	suppressed := 0
	for _, id := range suppressedHosts {
		if len(changes[id]) > 0 {
			suppressed++
		}
		delete(changes, id)
	}
	if len(suppressedHosts) > 0 {
		attempts = slices.DeleteFunc(attempts, func(a resource.ConfigEnforcementAttempt) bool { return slices.Contains(suppressedHosts, a.HostID) })
	}
	if len(changes) == 0 && suppressed > 0 {
		return finish(resource.EnforceHeld, fmt.Sprintf("enforcement is suppressed on %d Host(s) with drift; acting as detect there", suppressed), attempts, cleared)
	}
	if len(changes) == 0 {
		message := ""
		if n := countSuspended(attempts); n > 0 {
			message = fmt.Sprintf("%d item(s) suspended after %d applies each", n, resource.MaxEnforceAttempts)
		}
		return finish(resource.EnforceClean, message, attempts, cleared)
	}
	// A Host in a protected environment is enforced only if the owner was shown
	// it; one that newly matched is observed but left alone (ADR-078 §3).
	message := ""
	if suppressed > 0 {
		message = fmt.Sprintf("enforcement is suppressed on %d Host(s)", suppressed)
	}
	var left []resource.ID
	if standing {
		left = slices.DeleteFunc(slices.Clone(need.protected), func(id resource.ID) bool { return slices.Contains(approval.ProtectedHosts, id) })
	}
	if len(left) > 0 {
		attempts = slices.DeleteFunc(attempts, func(a resource.ConfigEnforcementAttempt) bool { return slices.Contains(left, a.HostID) })
		for _, id := range left {
			delete(changes, id)
		}
		message = "Hosts in protected environments that no owner approved are observed only"
		if suppressed > 0 {
			message += "; " + fmt.Sprintf("enforcement is suppressed on %d Host(s)", suppressed)
		}
		if len(changes) == 0 {
			return finish(resource.EnforceHeld, message+"; acting as detect", nil, cleared)
		}
	}
	ids := make([]resource.ID, 0, len(changes))
	for id := range changes {
		ids = append(ids, id)
	}
	// The editor's role must still cover every environment acted on (ADR-111 §6).
	if missing, err := s.actors.storedMissing(ctx, principal, ids, domain.PermissionInventoryWrite, domain.PermissionRunsExecute); err != nil {
		return nil, err
	} else if missing != "" {
		return finish(resource.EnforceHeld, "the assignment's last editor can no longer run it: "+missing, nil, cleared)
	}
	blocked, decision, reason, err := s.gate.skipBlockedHosts(ctx, resource.ConfigPolicyPathEnforce, principal, plan, assignment, parsed, ids)
	if err != nil {
		return nil, err
	}
	if len(blocked) > 0 {
		attempts = slices.DeleteFunc(attempts, func(a resource.ConfigEnforcementAttempt) bool { return slices.Contains(blocked, a.HostID) })
		for _, id := range blocked {
			delete(changes, id)
		}
		if message != "" {
			reason = message + "; " + reason
		}
		message = reason
		if len(changes) == 0 {
			return finish(resource.EnforceHeld, message+"; acting as detect", attempts, cleared)
		}
	}
	// The confirmation of protected environments stored with the assignment
	// covers the apply only under a standing approval that names the Hosts.
	if standing {
		ctx = domain.WithConfirmedEnvironments(ctx, assignment.ConfirmEnvironment)
	}
	operations, err := s.applyService.prepareApply(ctx, principal, plan, assignment, parsed, changes, standing)
	var protected *domain.ProtectedEnvironmentError
	switch {
	case errors.As(err, &protected):
		return hold("a Host is in a protected environment the assignment does not confirm; acting as detect")
	case errors.Is(err, resource.ErrConfigPlanNotApplicable):
		return skip(err.Error())
	case err != nil:
		return nil, err
	}
	recorded, err := finish(resource.EnforceApplying, message, attempts, cleared)
	if err != nil || recorded == nil {
		// nil without an error: another replica handled this check first.
		return nil, err
	}
	if err := s.configurations.CreateConfigApply(ctx, plan, operations, decision); err != nil {
		return nil, err
	}
	return &resource.EnforceResult{Outcome: resource.EnforceApplying, Message: message, Operations: len(operations)}, nil
}

// enforcementDecision picks the drifted items to apply: those under the attempt
// cap whose backoff has passed, without any that need an item held back. It
// returns the attempts to store and the ones to forget.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *ConfigEnforcementService) enforcementDecision(view *ConfigPlanView, parsed *resource.ParsedConfiguration, assignment *resource.ConfigAssignment,
	stored []resource.ConfigEnforcementAttempt, checked time.Time, interval time.Duration) (map[resource.ID][]plannedChange, []resource.ConfigEnforcementAttempt, []resource.ConfigEnforcementKey) {
	byKey := map[resource.ConfigEnforcementKey]resource.ConfigEnforcementAttempt{}
	for _, row := range stored {
		byKey[resource.ConfigEnforcementKey{HostID: row.HostID, ItemID: row.ItemID}] = row
	}
	requires := map[string][]string{}
	for _, item := range parsed.Document.Items {
		requires[item.ID] = item.Requires
	}
	changes := map[resource.ID][]plannedChange{}
	var attempts []resource.ConfigEnforcementAttempt
	var cleared []resource.ConfigEnforcementKey
	for _, host := range view.Hosts {
		if host.State != ConfigHostObserved {
			continue
		}
		held := map[string]bool{}
		var drifted []ConfigPlanItemView
		for _, item := range host.Items {
			key := resource.ConfigEnforcementKey{HostID: host.HostID, ItemID: item.ID}
			row, seen := byKey[key]
			switch item.Status { //nolint:exhaustive // other statuses leave the row as it is
			case configv1.StatusCompliant:
				// A row of an older assignment version, or one that stayed calm, is forgotten.
				if seen && (row.AssignmentVersion != assignment.ResourceVersion || checked.Sub(row.LastAttemptAt) >= enforceCalm(interval)) {
					cleared = append(cleared, key)
				}
			case configv1.StatusDrifted:
				drifted = append(drifted, item)
				if seen && row.AssignmentVersion != assignment.ResourceVersion {
					seen = false
				}
				switch {
				case seen && row.Attempts >= resource.MaxEnforceAttempts:
					held[item.ID] = true
					// Out of attempts and still drifted: suspend it, once, with the reason.
					if row.SuspendedAt.IsZero() {
						row.SuspendedAt = checked.UTC()
						row.SuspendedReason = fmt.Sprintf("drifted again after %d applies; enforcement stopped for this item until the assignment is edited or the item stays compliant", row.Attempts)
						attempts = append(attempts, row)
					}
				case seen && checked.Before(row.LastAttemptAt.Add(enforceBackoff(interval, row.Attempts))):
					held[item.ID] = true
				}
			}
		}
		// An item whose dependency is held back is held too.
		for changed := true; changed; {
			changed = false
			for _, item := range drifted {
				if !held[item.ID] && slices.ContainsFunc(requires[item.ID], func(id string) bool { return held[id] }) {
					held[item.ID], changed = true, true
				}
			}
		}
		for _, item := range drifted {
			if held[item.ID] {
				continue
			}
			key := resource.ConfigEnforcementKey{HostID: host.HostID, ItemID: item.ID}
			row, seen := byKey[key]
			count := 1
			if seen && row.AssignmentVersion == assignment.ResourceVersion {
				count = row.Attempts + 1
			}
			attempts = append(attempts, resource.ConfigEnforcementAttempt{AssignmentID: assignment.ID, AssignmentVersion: assignment.ResourceVersion,
				HostID: host.HostID, ItemID: item.ID, Attempts: count, LastAttemptAt: checked.UTC()})
			changes[host.HostID] = append(changes[host.HostID], plannedChange{itemID: item.ID, fingerprint: item.Fingerprint})
		}
	}
	return changes, attempts, cleared
}

// countSuspended counts the attempt rows that were suspended in this decision.
func countSuspended(attempts []resource.ConfigEnforcementAttempt) int {
	n := 0
	for _, a := range attempts {
		if !a.SuspendedAt.IsZero() {
			n++
		}
	}
	return n
}
