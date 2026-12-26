package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// Configurations and Config Assignments (ADR-076 §7, ADR-078 §3, ADR-079 §2).
// Reading a Configuration needs inventory:read, and an assignment also
// operations:read. Publishing and deleting a Configuration need
// inventory:write, every assignment write also runs:execute. A write that
// involves a secret reference needs an owner's session. The store audits every
// write. Nothing here observes or changes a Host; plans are in
// managed_config_plans.go.

// ErrSecretConfigurationOwnerRequired refuses publishing or assigning a secret
// reference without an owner's session.
var ErrSecretConfigurationOwnerRequired = errors.New("a workspace owner session is required for a configuration with secret references")

var (
	errNoConfigurations  = fmt.Errorf("%w: this server stores no configurations", domain.ErrInvalidInput)
	errSecretUnavailable = fmt.Errorf("%w: a referenced secret version is unavailable; refer to a version of a secret with purpose %q",
		domain.ErrInvalidInput, secrets.PurposeConfigurationItem)
)

// AgentBindings finds the agent bound to a Host.
type AgentBindings interface {
	HostAgent(ctx context.Context, workspaceID domain.WorkspaceID, hostID string) (*resource.Agent, error)
}

// authorizeConfigurations authorizes before anything is read, so a caller
// without permission learns nothing.
func (s *configReader) authorizeConfigurations(principal domain.Principal, permissions ...domain.Permission) error {
	if principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return domain.ErrPermissionDenied
	}
	for _, permission := range permissions {
		if !principal.Role.Allows(permission) {
			return domain.ErrPermissionDenied
		}
	}
	if s.configurations == nil {
		return errNoConfigurations
	}
	return nil
}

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

func authorizeSecretConfiguration(principal domain.Principal) error {
	if !principal.Role.Allows(domain.PermissionConfigSecretsManage) || principal.APITokenID != 0 {
		return ErrSecretConfigurationOwnerRequired
	}
	return nil
}

// parseForPublish parses a submitted document and checks that the caller may
// publish it and that every secret it refers to may be referred to.
func (s *ConfigurationService) parseForPublish(ctx context.Context, principal domain.Principal, document []byte) (*resource.ParsedConfiguration, error) {
	parsed, err := resource.ParseConfigurationDocument(document)
	if err != nil {
		return nil, err
	}
	if len(parsed.SecretRefs) == 0 {
		return parsed, nil
	}
	if err := authorizeSecretConfiguration(principal); err != nil {
		return nil, err
	}
	for _, ref := range parsed.SecretRefs {
		if err := s.checkItemSecret(ctx, principal, ref); err != nil {
			return nil, err
		}
	}
	return parsed, nil
}

func (s *ConfigurationService) checkItemSecret(ctx context.Context, principal domain.Principal, ref configv1.SecretRef) error {
	if s.secretReader == nil {
		return errors.New("configuration secret validation is unavailable")
	}
	metadata, err := s.secretReader.Describe(ctx, principal, ref.ID)
	if errors.Is(err, secrets.ErrNotFound) {
		return errSecretUnavailable
	}
	if err != nil {
		return fmt.Errorf("describe referenced secret: %w", err)
	}
	if metadata.Purpose != secrets.PurposeConfigurationItem || metadata.RetiredAt != nil {
		return errSecretUnavailable
	}
	versions, err := s.secretReader.Versions(ctx, principal, ref.ID)
	if err != nil {
		return fmt.Errorf("list referenced secret versions: %w", err)
	}
	for _, version := range versions {
		// #nosec G115 -- the protocol refuses a version below 1.
		if version.Ref.Version == uint64(ref.Version) && version.RetiredAt == nil {
			return nil
		}
	}
	return errSecretUnavailable
}

// CreateConfiguration stores a Configuration with its first revision. source,
// if not nil, is where the publisher says the document came from (ADR-090), and
// review who they say reviewed it, which needs a source (ADR-094).
func (s *ConfigurationService) CreateConfiguration(ctx context.Context, principal domain.Principal, name string, document []byte,
	source *resource.ConfigSource, review *resource.ConfigReview) (*resource.Configuration, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryWrite); err != nil {
		return nil, err
	}
	if err := validateOrigin(source, review); err != nil {
		return nil, err
	}
	parsed, err := s.parseForPublish(ctx, principal, document)
	if err != nil {
		return nil, err
	}
	configuration, first, err := resource.NewConfiguration(principal.WorkspaceID, name, parsed, principal.UserID, time.Now().UTC())
	if err != nil {
		return nil, err
	}
	first.Source, first.Review = source, review
	if err := s.configurations.CreateConfiguration(ctx, configuration, first); err != nil {
		return nil, err
	}
	return configuration, nil
}

// ConfigurationCheck describes a document that create would accept.
type ConfigurationCheck struct {
	Items int `json:"items"`
	// SecretReferences counts the items whose content is a secret.
	SecretReferences int `json:"secretReferences"`
	// SHA256 is the digest its revision would have.
	SHA256 string `json:"sha256"`
}

// ValidateConfiguration checks a document as CreateConfiguration does, for the
// callers who may create one, and stores nothing.
func (s *ConfigurationService) ValidateConfiguration(ctx context.Context, principal domain.Principal, document []byte) (*ConfigurationCheck, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryWrite); err != nil {
		return nil, err
	}
	parsed, err := s.parseForPublish(ctx, principal, document)
	if err != nil {
		return nil, err
	}
	return &ConfigurationCheck{Items: len(parsed.Document.Items), SecretReferences: len(parsed.SecretRefs), SHA256: parsed.SHA256}, nil
}

// PublishConfigurationRevision adds the revision after expected, the latest the
// caller saw. No Host is affected until an assignment is moved to it. With
// ifChanged, a document the latest revision already holds publishes nothing and
// returns that revision, with its own source (ADR-090 §3), unless it has no
// review and this publish does: then the review is recorded (ADR-094 §1).
func (s *ConfigurationService) PublishConfigurationRevision(ctx context.Context, principal domain.Principal, id resource.ID,
	expected uint64, document []byte, source *resource.ConfigSource, review *resource.ConfigReview, ifChanged bool) (*resource.ConfigurationRevision, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryWrite); err != nil {
		return nil, err
	}
	if err := validateOrigin(source, review); err != nil {
		return nil, err
	}
	configuration, err := s.configurations.GetConfiguration(ctx, principal.WorkspaceID, string(id))
	if err != nil {
		return nil, err
	}
	if expected != configuration.LatestRevision {
		return nil, resource.ErrConflict
	}
	parsed, err := s.parseForPublish(ctx, principal, document)
	if err != nil {
		return nil, err
	}
	if ifChanged {
		latest, err := s.configurations.GetConfigurationRevision(ctx, principal.WorkspaceID, configuration.ID, expected)
		if err != nil {
			return nil, err
		}
		if latest.SHA256 == parsed.SHA256 && (review == nil || latest.Review != nil) {
			return latest, nil
		}
	}
	revision := resource.NewConfigurationRevision(principal.WorkspaceID, configuration.ID, expected+1, parsed, principal.UserID, time.Now().UTC())
	revision.Source, revision.Review = source, review
	if err := s.configurations.PublishConfigurationRevision(ctx, revision); err != nil {
		return nil, err
	}
	return revision, nil
}

func validateOrigin(source *resource.ConfigSource, review *resource.ConfigReview) error {
	if source == nil {
		if review != nil {
			return fmt.Errorf("%w: a review needs a source", domain.ErrInvalidInput)
		}
		return nil
	}
	if err := source.Validate(); err != nil {
		return err
	}
	if review == nil {
		return nil
	}
	return review.Validate()
}

// DeleteConfiguration removes a Configuration that no assignment uses.
func (s *ConfigurationService) DeleteConfiguration(ctx context.Context, principal domain.Principal, id resource.ID, latest uint64) error {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryWrite); err != nil {
		return err
	}
	return s.configurations.DeleteConfiguration(ctx, principal.WorkspaceID, id, latest)
}

// GetConfiguration finds a Configuration by ID or name.
func (s *ConfigurationService) GetConfiguration(ctx context.Context, principal domain.Principal, ref string) (*resource.Configuration, error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	return s.configurations.GetConfiguration(ctx, principal.WorkspaceID, ref)
}

func (s *ConfigurationService) ListConfigurations(ctx context.Context, principal domain.Principal, after resource.ID, limit int) (*resource.Page[resource.Configuration], error) {
	if err := s.reader.authorizeConfigurations(principal, domain.PermissionInventoryRead); err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.configurations.ListConfigurations(ctx, principal.WorkspaceID, after, limit)
	if err != nil {
		return nil, err
	}
	page := &resource.Page[resource.Configuration]{Items: found}
	if len(found) == limit {
		page.NextCursor = string(found[len(found)-1].ID)
	}
	return page, nil
}

// GetConfigurationRevision returns one revision of the Configuration ref names.
func (s *ConfigurationService) GetConfigurationRevision(ctx context.Context, principal domain.Principal, ref string, number uint64) (*resource.ConfigurationRevision, error) {
	configuration, err := s.GetConfiguration(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	return s.configurations.GetConfigurationRevision(ctx, principal.WorkspaceID, configuration.ID, number)
}

// GetConfigurationRevisionByDigest returns the highest-numbered revision of the
// Configuration ref names whose document has the digest ("sha256:..."). The
// stored document is hashed again and refused if it differs (ADR-094 §4).
func (s *ConfigurationService) GetConfigurationRevisionByDigest(ctx context.Context, principal domain.Principal, ref, digest string) (*resource.ConfigurationRevision, error) {
	parsed, err := resource.ParseRevisionDigest(digest)
	if err != nil {
		return nil, err
	}
	configuration, err := s.GetConfiguration(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	revision, err := s.configurations.FindConfigurationRevision(ctx, principal.WorkspaceID, configuration.ID, parsed)
	if err != nil {
		return nil, err
	}
	if err := revision.VerifyDigest(); err != nil {
		return nil, err
	}
	return revision, nil
}

// ListConfigurationRevisions lists revisions without their documents.
func (s *ConfigurationService) ListConfigurationRevisions(ctx context.Context, principal domain.Principal, ref string,
	after uint64, limit int) (*resource.Page[resource.ConfigurationRevision], error) {
	configuration, err := s.GetConfiguration(ctx, principal, ref)
	if err != nil {
		return nil, err
	}
	limit = resource.PageLimit(limit)
	found, err := s.configurations.ListConfigurationRevisions(ctx, principal.WorkspaceID, configuration.ID, after, limit)
	if err != nil {
		return nil, err
	}
	for i := range found {
		found[i].Document = nil
	}
	page := &resource.Page[resource.ConfigurationRevision]{Items: found}
	if len(found) == limit {
		page.NextCursor = fmt.Sprint(found[len(found)-1].Number)
	}
	return page, nil
}

// hasSecrets reports whether a stored revision refers to a secret. A revision
// that cannot be read is an error, never taken as free of secrets.
func (s *configReader) hasSecrets(ctx context.Context, workspaceID domain.WorkspaceID, configurationID resource.ID, number uint64) (bool, error) {
	revision, err := s.configurations.GetConfigurationRevision(ctx, workspaceID, configurationID, number)
	if err != nil {
		return false, err
	}
	parsed, err := resource.ParseConfigurationDocument(revision.Document)
	if err != nil {
		return false, errors.New("read stored configuration revision")
	}
	return len(parsed.SecretRefs) > 0, nil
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
	case len(set.Matched) == 0:
		return nil, fmt.Errorf("%w: the target rule matches no hosts", domain.ErrInvalidInput)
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

// hostBinding is the resource.HostBinding of the Host as it is now, with the
// connector its profile's current revision names.
func (s *configReader) hostBinding(ctx context.Context, host *resource.Host) (string, error) {
	binding, _, err := s.hostBindingAndConnector(ctx, host)
	return binding, err
}

func (s *configReader) hostBindingAndConnector(ctx context.Context, host *resource.Host) (string, resource.ConnectorKind, error) {
	workspaceID := host.Metadata.WorkspaceID
	var current *resource.AccessProfileRevision
	if host.Spec.AccessProfileID != "" {
		profile, err := s.profiles.GetAccessProfile(ctx, workspaceID, host.Spec.AccessProfileID)
		if err != nil && !errors.Is(err, resource.ErrAccessProfileNotFound) {
			return "", "", err
		}
		if err == nil {
			if current, err = s.profiles.GetAccessProfileRevision(ctx, workspaceID, profile.ID, profile.CurrentRevision); err != nil {
				return "", "", err
			}
		}
	}
	var connector resource.ConnectorKind
	if current != nil {
		connector = current.Spec.Connector
	}
	var agentID string
	var epoch int64
	if connector == resource.ConnectorAgent {
		if s.agentBindings == nil {
			return "", "", fmt.Errorf("%w: this server cannot accept agent hosts", domain.ErrInvalidInput)
		}
		agent, err := s.agentBindings.HostAgent(ctx, workspaceID, string(host.Metadata.ID))
		if err != nil && !errors.Is(err, resource.ErrHostNotBound) {
			return "", "", err
		}
		if err == nil {
			agentID, epoch = agent.ID, agent.BindingEpoch
		}
	}
	binding, err := resource.HostBinding(host, current, agentID, epoch)
	return binding, connector, err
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
// hosts its rule matches today, not by a new definition.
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
