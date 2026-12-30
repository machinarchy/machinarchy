package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// authorizeAssignmentSave is authorizeConfigurations for saving an assignment:
// inventory write and runs:execute in at least one environment. checkAssignment
// then needs both in every environment the rule matches (ADR-111 §6).
func (s *configReader) authorizeAssignmentSave(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 ||
		!principal.AllowsSomewhere(domain.PermissionInventoryWrite) || !principal.AllowsSomewhere(domain.PermissionRunsExecute) {
		return domain.ErrPermissionDenied
	}
	if s.configurations == nil {
		return errNoConfigurations
	}
	return nil
}

// checkEnforceMode refuses enforce mode where the Control Manager could not
// enforce: no enforcement store. Where an apply needs approval the assignment
// is saved and acts as detect until an owner approves it (ADR-078 §3).
func (s *ConfigAssignmentService) checkEnforceMode(spec resource.ConfigAssignmentSpec) error {
	if spec.Mode != resource.ModeEnforce {
		return nil
	}
	if spec.LocalConvergence && s.catalogs == nil {
		return fmt.Errorf("%w: this server cannot issue catalogs for local convergence", domain.ErrInvalidInput)
	}
	if s.enforcements == nil || s.reconciliations == nil || s.standing == nil {
		return ErrNoEnforcement
	}
	return nil
}

// checkAssignment resolves the rule as it matches now, refuses a match above
// maxTargets or in an unconfirmed protected environment, and returns the Hosts
// to record as accepted: none unless the revision, or the one it replaces,
// refers to a secret.
func (s *ConfigAssignmentService) checkAssignment(ctx context.Context, principal domain.Principal, spec resource.ConfigAssignmentSpec,
	replacesSecrets bool, expectTargetsHash string) ([]resource.AcceptedHost, error) {
	secretBearing, err := s.reader.hasSecrets(ctx, principal.WorkspaceID, spec.ConfigurationID, spec.Revision)
	if err != nil {
		return nil, err
	}
	if secretBearing || replacesSecrets {
		if err := authorizeSecretConfiguration(principal); err != nil {
			return nil, err
		}
	}
	// An owner accepts exact Hosts, so they must say which ones they reviewed.
	if secretBearing && expectTargetsHash == "" {
		return nil, fmt.Errorf("%w: a revision with secret references needs expectTargetsHash from a target preview", domain.ErrInvalidInput)
	}
	set, err := s.targets.resolveTargets(ctx, principal.WorkspaceID, spec.Targets)
	if err != nil {
		return nil, err
	}
	if expectTargetsHash != "" && expectTargetsHash != set.TargetsHash {
		return nil, resource.ErrTargetsChanged
	}
	switch {
	case len(set.Matched) == 0 && spec.WaitForHosts:
		return nil, s.checkWaiting(ctx, principal, spec, secretBearing)
	case len(set.Matched) == 0:
		return nil, errRuleMatchesNoHosts
	case len(set.Matched) > spec.MaxTargets:
		return nil, fmt.Errorf("%w: the rule matches %d hosts, more than maxTargets %d", domain.ErrInvalidInput, len(set.Matched), spec.MaxTargets)
	}
	environments := make([]int, len(set.Matched))
	for i := range set.Matched {
		environments[i] = set.Matched[i].Metadata.EnvironmentID
	}
	// Who saves needs operator rights in every environment the rule matches
	// now; hosts that join later are not re-checked (ADR-111 §6).
	for _, permission := range []domain.Permission{domain.PermissionInventoryWrite, domain.PermissionRunsExecute} {
		if err := s.scope.requireIn(ctx, principal, permission, environments...); err != nil {
			return nil, err
		}
	}
	// Only the assignment's stored confirmation counts.
	if err := s.scope.guardEnvironments(domain.WithConfirmedEnvironments(ctx, spec.ConfirmEnvironment), principal.WorkspaceID, environments...); err != nil {
		return nil, err
	}
	if !secretBearing {
		return nil, nil
	}
	accepted := make([]resource.AcceptedHost, len(set.Matched))
	for i := range set.Matched {
		binding, err := s.reader.hostBinding(ctx, &set.Matched[i])
		if err != nil {
			return nil, err
		}
		accepted[i] = resource.AcceptedHost{HostID: set.Matched[i].Metadata.ID, Binding: binding}
	}
	return accepted, nil
}

// errRuleMatchesNoHosts refuses a rule without a Host.
var errRuleMatchesNoHosts = fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)

// checkWaiting accepts a rule that matches no Host yet. It takes the place of
// the checks by matched Host, so it judges the environment that the rule names:
// whoever saves needs the same rights there, and a protected one its name.
// Without such an environment nobody could say where the rule will act.
func (s *ConfigAssignmentService) checkWaiting(ctx context.Context, principal domain.Principal, spec resource.ConfigAssignmentSpec, secretBearing bool) error {
	if secretBearing {
		return fmt.Errorf("%w: a revision with secret references cannot wait for its hosts, because an owner accepts the exact hosts", domain.ErrInvalidInput)
	}
	name := resource.RuleEnvironment(spec.Targets)
	if name == "" {
		return fmt.Errorf("%w: the target rule matches no hosts; to wait for the first one it must name its environment, for example environment=staging", domain.ErrInvalidInput)
	}
	id, err := s.targets.environmentNamed(ctx, principal, name)
	if err != nil {
		return err
	}
	if id == 0 {
		return fmt.Errorf("%w: the target rule matches no hosts, and there is no environment %q", domain.ErrInvalidInput, name)
	}
	for _, permission := range []domain.Permission{domain.PermissionInventoryWrite, domain.PermissionRunsExecute} {
		if err := s.scope.requireIn(ctx, principal, permission, id); err != nil {
			return err
		}
	}
	return s.scope.guardEnvironments(domain.WithConfirmedEnvironments(ctx, spec.ConfirmEnvironment), principal.WorkspaceID, id)
}

// CreateConfigAssignment pins a revision to a target rule. expectTargetsHash,
// from a preview, binds the rule to the reviewed Hosts; a revision with secret
// references requires it.
func (s *ConfigAssignmentService) CreateConfigAssignment(ctx context.Context, principal domain.Principal, name string,
	spec resource.ConfigAssignmentSpec, expectTargetsHash string) (*resource.ConfigAssignment, error) {
	if err := s.reader.authorizeAssignmentSave(principal); err != nil {
		return nil, err
	}
	assignment, err := resource.NewConfigAssignment(principal.WorkspaceID, name, spec, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	if err := s.checkEnforceMode(assignment.ConfigAssignmentSpec); err != nil {
		return nil, err
	}
	assignment.UpdatedByTokenID = principal.APITokenID
	if assignment.AcceptedHosts, err = s.checkAssignment(ctx, principal, assignment.ConfigAssignmentSpec, false, expectTargetsHash); err != nil {
		return nil, err
	}
	if err := s.configurations.CreateConfigAssignment(ctx, assignment); err != nil {
		return nil, err
	}
	return assignment, nil
}

// requireStoredAssignment is requireStoredWork for a stored assignment: by the
// hosts its rule matches today, not by a new definition. While it matches none,
// also when it waits for its first Host, only who saved it and who has the
// rights everywhere may change it: hosts may also have moved elsewhere.
func (s *ConfigAssignmentService) requireStoredAssignment(ctx context.Context, principal domain.Principal, assignment *resource.ConfigAssignment) error {
	if sameActor(principal, assignment.UpdatedBy, assignment.UpdatedByTokenID) {
		return nil
	}
	environments, err := s.targets.ruleEnvironments(ctx, principal.WorkspaceID, assignment.Targets)
	if err != nil {
		return err
	}
	return s.actors.requireStoredWork(ctx, principal, environments, domain.PermissionInventoryWrite, domain.PermissionRunsExecute)
}

// requirePauser is the check for setting and ending a pause of an assignment.
// Unlike changing or deleting it, being who saved it last does not stand in for
// the role: a pause and its end say what happens on the Hosts, so whoever does
// it needs the rights in every environment the rule matches now (ADR-131 §2).
// A rule that matches nothing has no Host to ask about, so its last saver may.
// One that cannot be resolved (a deleted group) is not such a rule: it takes the
// role in the workspace.
func (s *ConfigAssignmentService) requirePauser(ctx context.Context, principal domain.Principal, assignment *resource.ConfigAssignment) error {
	var environments []int
	set, err := s.targets.resolveTargets(ctx, principal.WorkspaceID, assignment.Targets)
	switch {
	case errors.Is(err, domain.ErrInvalidInput): // no Hosts known: the workspace role
	case err != nil:
		return err
	case len(set.Matched) == 0 && sameActor(principal, assignment.UpdatedBy, assignment.UpdatedByTokenID):
		return nil
	default:
		for i := range set.Matched {
			environments = append(environments, set.Matched[i].Metadata.EnvironmentID)
		}
	}
	return s.actors.requireStoredWork(ctx, principal, environments, domain.PermissionInventoryWrite, domain.PermissionRunsExecute)
}

// UpdateConfigAssignment replaces the spec and makes the caller the last
// editor. For a revision with secret references it is also how an owner accepts
// the Hosts again.
func (s *ConfigAssignmentService) UpdateConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64,
	spec resource.ConfigAssignmentSpec, expectTargetsHash string) (*resource.ConfigAssignment, error) {
	if err := s.reader.authorizeAssignmentSave(principal); err != nil {
		return nil, err
	}
	if err := spec.Validate(); err != nil {
		return nil, err
	}
	if err := s.checkEnforceMode(spec); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if assignment.ResourceVersion != expected {
		return nil, resource.ErrConflict
	}
	if err := s.requireStoredAssignment(ctx, principal, assignment); err != nil {
		return nil, err
	}
	replacesSecrets, err := s.reader.hasSecrets(ctx, principal.WorkspaceID, assignment.ConfigurationID, assignment.Revision)
	if err != nil {
		return nil, err
	}
	accepted, err := s.checkAssignment(ctx, principal, spec, replacesSecrets, expectTargetsHash)
	if err != nil {
		return nil, err
	}
	assignment.ConfigAssignmentSpec, assignment.AcceptedHosts = spec, accepted
	assignment.UpdatedAt, assignment.UpdatedBy, assignment.UpdatedByTokenID = time.Now().UTC(), principal.UserID, principal.APITokenID
	if err := s.configurations.UpdateConfigAssignment(ctx, assignment, expected); err != nil {
		return nil, err
	}
	return assignment, nil
}

// DeleteConfigAssignment removes an assignment. It changes no Host and takes
// access away, so it needs no owner; it needs the rights where the rule acts
// today, or to be who saved it last.
func (s *ConfigAssignmentService) DeleteConfigAssignment(ctx context.Context, principal domain.Principal, id resource.ID, expected uint64) error {
	if err := s.reader.authorizeAssignmentSave(principal); err != nil {
		return err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return err
	}
	if err := s.requireStoredAssignment(ctx, principal, assignment); err != nil {
		return err
	}
	return s.configurations.DeleteConfigAssignment(ctx, principal.WorkspaceID, id, expected)
}

// GetConfigAssignment finds an assignment by ID or name and reports which
// accepted Hosts need acceptance again.
func (s *ConfigAssignmentService) GetConfigAssignment(ctx context.Context, principal domain.Principal, ref string) (*resource.ConfigAssignment, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	assignment, err := s.configurations.GetConfigAssignment(ctx, principal.WorkspaceID, ref)
	if err != nil {
		return nil, err
	}
	if assignment.Enforcement, err = s.enforcementService.enforcementStatus(ctx, assignment); err != nil {
		return nil, err
	}
	if assignment.WaitingForHosts, err = s.waitingForHosts(ctx, assignment); err != nil {
		return nil, err
	}
	for _, accepted := range assignment.AcceptedHosts {
		host, err := s.hosts.GetHost(ctx, principal.WorkspaceID, accepted.HostID)
		if errors.Is(err, resource.ErrHostNotFound) {
			assignment.AcceptanceRequired = append(assignment.AcceptanceRequired, accepted.HostID)
			continue
		}
		if err != nil {
			return nil, err
		}
		binding, err := s.reader.hostBinding(ctx, host)
		if err != nil {
			return nil, err
		}
		if binding != accepted.Binding {
			assignment.AcceptanceRequired = append(assignment.AcceptanceRequired, accepted.HostID)
		}
	}
	return assignment, nil
}

func (s *ConfigAssignmentService) waitingForHosts(ctx context.Context, assignment *resource.ConfigAssignment) (bool, error) {
	if s.reconciliations == nil {
		return false, nil
	}
	return waitsForHosts(ctx, s.targets, s.reconciliations, assignment)
}

// waitsForHosts reports whether the assignment waits for its first Host: its
// rule names an environment, matches nothing, and no check was ever recorded.
// Once there was a check its hosts are gone, which is not the same.
func waitsForHosts(ctx context.Context, targets *targetResolver, history resource.ConfigReconciliationRepository, assignment *resource.ConfigAssignment) (bool, error) {
	if resource.RuleEnvironment(assignment.Targets) == "" {
		return false, nil
	}
	checks, err := history.ListConfigReconciliations(ctx, assignment.WorkspaceID, assignment.ID, 1)
	if err != nil || len(checks) > 0 {
		return false, err
	}
	set, err := targets.resolveTargets(ctx, assignment.WorkspaceID, assignment.Targets)
	if errors.Is(err, domain.ErrInvalidInput) || errors.Is(err, resource.ErrInvalidResource) {
		return false, nil // the check says why
	}
	return err == nil && len(set.Matched) == 0, err
}

func (s *ConfigAssignmentService) ListConfigAssignments(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.ConfigAssignment], error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead, domain.PermissionOperationsRead); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.configurations.ListConfigAssignments(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.ConfigAssignment]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}
