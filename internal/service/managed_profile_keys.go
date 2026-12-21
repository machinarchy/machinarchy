package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// SecretKeyGenerator makes SSH keys whose private half only the secret store
// keeps (ADR-108). The secret store implements it.
type SecretKeyGenerator interface {
	GenerateSSHKey(ctx context.Context, actor domain.Principal, name, description string) (secrets.GeneratedKey, error)
	RotateGeneratedSSHKey(ctx context.Context, actor domain.Principal, id string, expected uint64) (secrets.GeneratedKey, error)
	Delete(ctx context.Context, actor domain.Principal, id string) error
}

// GeneratedPublicKey is the non-secret half of a generated key.
type GeneratedPublicKey struct {
	PublicKey   string `json:"publicKey,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

// AccessProfileCreated is a new profile. When the server generated its key,
// the public key and fingerprint come with it; the private key is nowhere.
type AccessProfileCreated struct {
	resource.AccessProfile
	GeneratedPublicKey
}

// GeneratedProfileKey is a new key version added to a profile's secret. The
// profile still uses its old version until the owner pins this one (ADR-108 §3).
type GeneratedProfileKey struct {
	ProfileID     resource.ID `json:"profileId"`
	SecretVersion uint64      `json:"secretVersion"`
	GeneratedPublicKey
}

func (s *AccessProfileService) keyGenerator() (SecretKeyGenerator, error) {
	generator, ok := s.secretReader.(SecretKeyGenerator)
	if !ok {
		return nil, errors.New("access profile key generation is unavailable")
	}
	return generator, nil
}

func invalidProfile(message string) error {
	return fmt.Errorf("%w: %s", resource.ErrInvalidResource, message)
}

// secretFailure keeps a secret store refusal from reaching a client as more
// than its kind.
func secretFailure(err error) error {
	switch {
	case errors.Is(err, secrets.ErrUnauthorized):
		return ErrAccessProfileOwnerRequired
	case errors.Is(err, secrets.ErrConflict):
		return resource.ErrConflict
	case errors.Is(err, secrets.ErrNotFound):
		return resource.ErrAccessProfileNotFound
	case errors.Is(err, secrets.ErrInvalid):
		return invalidProfile("the profile's secret cannot hold a generated key")
	}
	return err
}

// CreateAccessProfileWithKey creates an ssh-key profile whose key the server
// generates (ADR-108 §1). The spec names no credential. If the profile cannot
// be created the new secret is retired.
func (s *AccessProfileService) CreateAccessProfileWithKey(ctx context.Context, principal domain.Principal, name, description string, spec resource.AccessProfileSpec) (*AccessProfileCreated, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	if spec.Credential.ID != "" || spec.Credential.Version != 0 {
		return nil, invalidProfile("generateKey takes no credential")
	}
	if spec.Connector != resource.ConnectorSSH || spec.Authentication != resource.AuthenticationPrivateKey {
		return nil, invalidProfile("generateKey needs an ssh profile with private-key authentication")
	}
	generator, err := s.keyGenerator()
	if err != nil {
		return nil, err
	}
	secretName := "key of " + strings.TrimSpace(name)
	if len(secretName) > 128 {
		secretName = secretName[:128]
	}
	key, err := generator.GenerateSSHKey(ctx, principal, secretName, "SSH key generated for the access profile "+strings.TrimSpace(name))
	if err != nil {
		return nil, secretFailure(err)
	}
	spec.Credential = resource.SecretReference{ID: key.Secret.ID, Version: key.Version}
	profile, err := s.CreateAccessProfile(ctx, principal, name, description, spec)
	if err != nil {
		// Nothing points at the secret yet, so retiring it leaves no pin.
		_ = generator.Delete(context.WithoutCancel(ctx), principal, key.Secret.ID) //nolint:errcheck // best effort; the original error is returned
		return nil, err
	}
	return &AccessProfileCreated{AccessProfile: *profile, GeneratedPublicKey: GeneratedPublicKey{PublicKey: key.PublicKey, Fingerprint: key.Fingerprint}}, nil
}

// GenerateAccessProfileKey adds a generated key as a new version of the
// profile's secret and returns its public key. The profile does not move
// (ADR-108 §3); rotating the credential pins the new version afterwards.
func (s *AccessProfileService) GenerateAccessProfileKey(ctx context.Context, principal domain.Principal, id resource.ID, expectedRevision uint64) (*GeneratedProfileKey, error) {
	if err := authorizeProfileOwner(principal); err != nil {
		return nil, err
	}
	profile, err := s.profiles.GetAccessProfile(ctx, principal.WorkspaceID, id)
	if err != nil {
		return nil, err
	}
	if profile.DeletedAt != nil {
		return nil, resource.ErrAccessProfileNotFound
	}
	if profile.CurrentRevision != expectedRevision {
		return nil, resource.ErrConflict
	}
	revision, err := s.profiles.GetAccessProfileRevision(ctx, principal.WorkspaceID, id, expectedRevision)
	if err != nil {
		return nil, err
	}
	spec := revision.Spec
	if spec.Connector == resource.ConnectorAgent || spec.Credential.ID == "" {
		return nil, ErrCredentialRotationUnsupported
	}
	generator, err := s.keyGenerator()
	if err != nil {
		return nil, err
	}
	meta, err := s.secretReader.Describe(ctx, principal, spec.Credential.ID)
	if err != nil {
		return nil, secretFailure(err)
	}
	key, err := generator.RotateGeneratedSSHKey(ctx, principal, spec.Credential.ID, meta.CurrentVersion)
	if err != nil {
		return nil, secretFailure(err)
	}
	return &GeneratedProfileKey{ProfileID: id, SecretVersion: key.Version, GeneratedPublicKey: GeneratedPublicKey{PublicKey: key.PublicKey, Fingerprint: key.Fingerprint}}, nil
}

// publicKeyOfPinned is the public key stored with the secret version a
// profile spec pins, or none when the version holds an uploaded key.
func (s *AccessProfileService) publicKeyOfPinned(ctx context.Context, principal domain.Principal, ref resource.SecretReference) GeneratedPublicKey {
	if s.secretReader == nil || ref.ID == "" || !principal.Role.Allows(domain.PermissionSecretsManage) {
		return GeneratedPublicKey{}
	}
	versions, err := s.secretReader.Versions(ctx, principal, ref.ID)
	if err != nil {
		return GeneratedPublicKey{}
	}
	line, fingerprint, err := secrets.PublicKeyOf(versions, ref.Version)
	if err != nil {
		return GeneratedPublicKey{}
	}
	return GeneratedPublicKey{PublicKey: line, Fingerprint: fingerprint}
}
