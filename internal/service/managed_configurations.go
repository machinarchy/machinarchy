package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/configv1"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/importfile"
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

// DocumentWithFiles puts the texts of files where contentFile: names them in
// the document, by the rules of an import (ADR-132 §1). A document that comes
// alone stays as it is.
func (s *ConfigurationService) DocumentWithFiles(principal domain.Principal, document importfile.File, files []importfile.File) ([]byte, error) {
	// The same right as create, publish and validate, which follow it: an
	// operator of one environment writes configurations (ADR-131).
	if err := s.reader.authorizeConfigurationWork(principal, domain.PermissionInventoryWrite); err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return []byte(document.Text), nil
	}
	if document.Name == "" {
		document.Name = "the document"
	}
	parsed, mistakes := importfile.ParseConfiguration(document, files)
	if len(mistakes) > 0 {
		return nil, &ImportRefusedError{Mistakes: mistakes}
	}
	return parsed.Canonical, nil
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
	if err := s.reader.authorizeConfigurationWork(principal, domain.PermissionInventoryWrite); err != nil {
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
	if err := s.reader.authorizeConfigurationWork(principal, domain.PermissionInventoryWrite); err != nil {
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
	if err := s.reader.authorizeConfigurationWork(principal, domain.PermissionInventoryWrite); err != nil {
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
	revision, err := s.configurations.GetConfigurationRevision(ctx, principal.WorkspaceID, configuration.ID, number)
	if err != nil {
		return nil, err
	}
	return readableRevision(principal, revision)
}

// readsConfigTexts reports whether the principal may read the text of
// Configurations: who may run commands somewhere may (ADR-132 §4, as ADR-106
// §3 for run templates). It holds a password that somebody typed by mistake.
func readsConfigTexts(principal domain.Principal) bool {
	return principal.AllowsSomewhere(domain.PermissionRunsExecute)
}

// readableRevision is the revision as the principal may see it: without
// readsConfigTexts, the names of its items take the place of the document.
func readableRevision(principal domain.Principal, revision *resource.ConfigurationRevision) (*resource.ConfigurationRevision, error) {
	if readsConfigTexts(principal) {
		return revision, nil
	}
	parsed, err := resource.ParseConfigurationDocument(revision.Document)
	if err != nil {
		return nil, errors.New("read stored configuration revision")
	}
	shown := *revision
	shown.Document, shown.TextHidden, shown.Items = nil, true, itemNames(parsed.Document.Items)
	return &shown, nil
}

// itemNames says what each item is about. The target comes from the same place
// as for conflicts, so a new type of item shows nothing by accident.
func itemNames(items []configv1.Item) []resource.ConfigItemName {
	names := make([]resource.ConfigItemName, len(items))
	for i, item := range items {
		names[i] = resource.ConfigItemName{ID: item.ID, Type: item.Type}
		if _, target, err := configv1.TargetKey(item); err == nil {
			names[i].Target = target
		}
	}
	return names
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
	return readableRevision(principal, revision)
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
