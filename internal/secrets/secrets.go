// Package secrets provides write-only secret management and purpose-bound
// runtime resolution. Plaintext never appears in metadata or event contracts.
package secrets

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/pkg/crypto"
)

var (
	ErrNotFound       = errors.New("secret not found")
	ErrUnauthorized   = errors.New("secret access denied")
	ErrInvalid        = errors.New("invalid secret request")
	ErrKeyUnavailable = errors.New("secret encryption key unavailable")
	ErrConflict       = errors.New("secret version conflict")
	// ErrVersionPinned refuses retiring a version that a current Access
	// Profile revision or an unfinished Operation target still pins (ADR-064).
	ErrVersionPinned = errors.New("secret version is still pinned")
)

// Ref names one secret version inside a workspace. Service sets WorkspaceID
// from the authenticated caller; it is never read from a request body.
type Ref struct {
	ID          string             `json:"id"`
	Version     uint64             `json:"version"`
	WorkspaceID domain.WorkspaceID `json:"-"`
}
type Metadata struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Description    string     `json:"description,omitempty"`
	Purpose        Purpose    `json:"purpose"`
	CurrentVersion uint64     `json:"currentVersion"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	RetiredAt      *time.Time `json:"retiredAt,omitempty"`
}
type Version struct {
	Ref       Ref        `json:"ref"`
	CreatedAt time.Time  `json:"createdAt"`
	CreatedBy int        `json:"createdBy,omitempty"`
	RetiredAt *time.Time `json:"retiredAt,omitempty"`
}
type Input struct {
	Name        string  `json:"name"`
	Description string  `json:"description,omitempty"`
	Purpose     Purpose `json:"purpose"`
	Value       string  `json:"value"`
}
type Ciphertext struct {
	KeyID        string
	AADVersion   int
	DataAADKeyID string
	WrappedDEK   []byte
	Value        []byte
}
type StoredVersion struct {
	Version
	Ciphertext Ciphertext
}
type RewrapCandidate struct {
	Ref        Ref
	Purpose    Purpose
	Ciphertext Ciphertext
}

// Rewrap replaces the stored envelope of one version, provided it is still
// wrapped under OldKeyID.
type Rewrap struct {
	Ref        Ref
	OldKeyID   string
	Ciphertext Ciphertext
}
type RewrapResult struct {
	KeyID     string `json:"keyId"`
	Rewrapped int    `json:"rewrapped"`
	Remaining int64  `json:"remaining"`
}

// Repository stores secrets. Every method that names a secret is scoped to a
// workspace (an int argument or Ref.WorkspaceID) and reports another
// workspace's secret as missing. Key rotation covers the whole installation:
// ListRewrapCandidates returns each candidate's workspace.
type Repository interface {
	CreateSecret(context.Context, Metadata, StoredVersion) error
	AppendSecretVersion(context.Context, string, uint64, StoredVersion) error
	GetSecret(ctx context.Context, workspaceID domain.WorkspaceID, id string) (Metadata, error)
	ListSecrets(ctx context.Context, workspaceID domain.WorkspaceID, limit int) ([]Metadata, error)
	GetSecretVersion(context.Context, Ref) (StoredVersion, error)
	ListSecretVersions(ctx context.Context, workspaceID domain.WorkspaceID, id string) ([]Version, error)
	RetireSecret(ctx context.Context, workspaceID domain.WorkspaceID, id string, actor int) error
	// RetireSecretVersion retires one version that is not the current one.
	RetireSecretVersion(context.Context, Ref, int) error
	ListRewrapCandidates(context.Context, string, int) ([]RewrapCandidate, error)
	RewrapSecretVersion(context.Context, Rewrap, int) error
	CountVersionsByKey(context.Context, string) (int64, error)
}

// PinChecker lists what still uses a secret version: current Access Profile
// revisions and the profile revisions of unfinished Operation targets.
type PinChecker interface {
	SecretVersionPins(context.Context, Ref) ([]string, error)
}

type WorkloadID string

const (
	WorkloadControlManager WorkloadID = "control-manager"
	// The value "operation-worker" is the dispatcher's old name, kept as is.
	WorkloadDispatcher WorkloadID = "operation-worker"
)

// ResolutionRequest binds a secret lookup to its authenticated workload and
// the exact resource snapshot that authorized the reference.
type ResolutionRequest struct {
	WorkloadID            WorkloadID
	Ref                   Ref
	Purpose               Purpose
	WorkspaceID           domain.WorkspaceID
	AccessProfileID       string
	AccessProfileRevision uint64
	HostID                string
	OperationID           string
}

type ResolutionAuthorizer interface {
	AuthorizeSecretResolution(context.Context, ResolutionRequest) error
}

type DenyAllResolutionAuthorizer struct{}

func (DenyAllResolutionAuthorizer) AuthorizeSecretResolution(context.Context, ResolutionRequest) error {
	return ErrUnauthorized
}

type Purpose string

const (
	PurposeSSHCredential Purpose = "ssh-credential" // #nosec G101 -- purpose identifier, not credential material
	PurposeOperation     Purpose = "operation"
	PurposeConfiguration Purpose = "runtime-configuration"
	// PurposeConfigurationItem is the only purpose a Configuration item may
	// refer to (ADR-079 §1).
	PurposeConfigurationItem Purpose = "configuration-item"
	// PurposeAgentSigning holds a controller signing seed for the agent
	// gateway (AUDIT M-3). It is a system purpose: only the controller
	// creates and reads these secrets (CreateSystem, ResolveSystem); the
	// owner API cannot rotate, delete or resolve them.
	PurposeAgentSigning Purpose = "agent-signing-key"
)

// systemPurpose reports purposes that only the controller itself manages.
func systemPurpose(p Purpose) bool { return p == PurposeAgentSigning }

type Service struct {
	repo       Repository
	keys       KeyProvider
	authorizer ResolutionAuthorizer
	random     io.Reader
	pins       PinChecker
}

// SetPinChecker installs the check RetireVersion needs; without one,
// RetireVersion refuses (fail closed).
func (s *Service) SetPinChecker(p PinChecker) { s.pins = p }

// RetireVersion retires one non-current version of a secret once nothing
// pins it (ADR-064). Retired versions no longer resolve.
func (s *Service) RetireVersion(ctx context.Context, actor domain.Principal, ref Ref) error {
	if err := authorize(actor); err != nil {
		return err
	}
	if ref.ID == "" || ref.Version == 0 || s.pins == nil {
		return ErrInvalid
	}
	ref.WorkspaceID = actor.WorkspaceID
	meta, err := s.repo.GetSecret(ctx, ref.WorkspaceID, ref.ID)
	if err != nil {
		return err
	}
	if meta.RetiredAt != nil {
		return ErrNotFound
	}
	if systemPurpose(meta.Purpose) {
		return ErrInvalid
	}
	if ref.Version == meta.CurrentVersion {
		return ErrConflict // rotate first; the newest version is the one new profiles use
	}
	pins, err := s.pins.SecretVersionPins(ctx, ref)
	if err != nil {
		return err
	}
	if len(pins) > 0 {
		return fmt.Errorf("%w by %s", ErrVersionPinned, strings.Join(pins, ", "))
	}
	return s.repo.RetireSecretVersion(ctx, ref, actor.UserID)
}

func New(repo Repository, keys KeyProvider, authorizer ResolutionAuthorizer) (*Service, error) {
	if repo == nil || keys == nil || authorizer == nil {
		return nil, errors.New("secret store requires repository, external key provider, and resolution authorizer")
	}
	return &Service{repo: repo, keys: keys, authorizer: authorizer, random: rand.Reader}, nil
}

func (s *Service) Create(ctx context.Context, actor domain.Principal, input Input) (Metadata, error) {
	if err := authorize(actor); err != nil {
		return Metadata{}, err
	}
	if err := validateInput(input); err != nil {
		return Metadata{}, err
	}
	idValue, err := resource.NewResourceID()
	if err != nil {
		return Metadata{}, err
	}
	id := string(idValue)
	now := time.Now().UTC()
	meta := Metadata{ID: id, Name: strings.TrimSpace(input.Name), Description: strings.TrimSpace(input.Description), Purpose: input.Purpose, CurrentVersion: 1, CreatedAt: now, UpdatedAt: now}
	stored, err := s.encrypt(ctx, Ref{ID: meta.ID, Version: 1, WorkspaceID: actor.WorkspaceID}, actor.UserID, input.Value, input.Purpose, now)
	if err != nil {
		return Metadata{}, err
	}
	if err = s.repo.CreateSecret(ctx, meta, stored); err != nil {
		return Metadata{}, err
	}
	return meta, nil
}
func (s *Service) Rotate(ctx context.Context, actor domain.Principal, id string, expected uint64, input Input) (Metadata, error) {
	if err := authorize(actor); err != nil {
		return Metadata{}, err
	}
	meta, err := s.repo.GetSecret(ctx, actor.WorkspaceID, id)
	if err != nil {
		return Metadata{}, err
	}
	if meta.RetiredAt != nil {
		return Metadata{}, ErrNotFound
	}
	if systemPurpose(meta.Purpose) {
		return Metadata{}, ErrInvalid // rotated through the agent signing-key actions
	}
	if expected != meta.CurrentVersion {
		return Metadata{}, ErrConflict
	}
	// A rotation changes only the value; name and purpose stay the secret's.
	input.Name, input.Purpose = meta.Name, meta.Purpose
	if err := validateInput(input); err != nil {
		return Metadata{}, err
	}
	now := time.Now().UTC()
	stored, err := s.encrypt(ctx, Ref{ID: id, Version: expected + 1, WorkspaceID: actor.WorkspaceID}, actor.UserID, input.Value, meta.Purpose, now)
	if err != nil {
		return Metadata{}, err
	}
	if err = s.repo.AppendSecretVersion(ctx, id, expected, stored); err != nil {
		return Metadata{}, err
	}
	// The returned value is re-read so the DB remains authoritative if a
	// concurrent rotation won.
	return s.repo.GetSecret(ctx, actor.WorkspaceID, id)
}
func (s *Service) Describe(ctx context.Context, actor domain.Principal, id string) (Metadata, error) {
	if err := authorize(actor); err != nil {
		return Metadata{}, err
	}
	return s.repo.GetSecret(ctx, actor.WorkspaceID, id)
}
func (s *Service) List(ctx context.Context, actor domain.Principal, limit int) ([]Metadata, error) {
	if err := authorize(actor); err != nil {
		return nil, err
	}
	return s.repo.ListSecrets(ctx, actor.WorkspaceID, limit)
}
func (s *Service) Versions(ctx context.Context, actor domain.Principal, id string) ([]Version, error) {
	if err := authorize(actor); err != nil {
		return nil, err
	}
	return s.repo.ListSecretVersions(ctx, actor.WorkspaceID, id)
}
func (s *Service) Delete(ctx context.Context, actor domain.Principal, id string) error {
	if err := authorize(actor); err != nil {
		return err
	}
	meta, err := s.repo.GetSecret(ctx, actor.WorkspaceID, id)
	if err != nil {
		return err
	}
	if systemPurpose(meta.Purpose) {
		return ErrInvalid // retired through the agent signing-key actions
	}
	return s.repo.RetireSecret(ctx, actor.WorkspaceID, id, actor.UserID)
}

// RewrapKey re-wraps stored DEKs under the provider's current KEK in a
// bounded, repeatable batch, across all workspaces. A version still on AAD v1
// or v2 is re-sealed as v3 at the same time. Version identity and plaintext
// are unchanged. Keep the old KEK configured until Remaining reaches zero.
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *Service) RewrapKey(ctx context.Context, actor domain.Principal, oldKeyID string, batchSize int) (RewrapResult, error) {
	if err := authorize(actor); err != nil {
		return RewrapResult{}, err
	}
	if ctx == nil || strings.TrimSpace(oldKeyID) == "" || len(oldKeyID) > 128 || batchSize < 1 || batchSize > 256 {
		return RewrapResult{}, ErrInvalid
	}
	newKeyID, err := s.keys.CurrentKeyID(ctx)
	if err != nil || newKeyID == "" {
		return RewrapResult{}, ErrKeyUnavailable
	}
	oldSpellings := keyIDSpellings(oldKeyID)
	if canonicalKeyID(oldKeyID) == canonicalKeyID(newKeyID) {
		return RewrapResult{}, ErrInvalid
	}
	if !s.keys.Owns(oldKeyID) {
		return RewrapResult{}, ErrKeyUnavailable // keep the old key configured until Remaining is 0
	}

	result := RewrapResult{KeyID: newKeyID}
	for _, spelling := range oldSpellings {
		if result.Rewrapped >= batchSize {
			break
		}
		candidates, err := s.repo.ListRewrapCandidates(ctx, spelling, batchSize-result.Rewrapped)
		if err != nil {
			return result, err
		}
		for _, candidate := range candidates {
			// The AAD binds the key ID exactly as it was stored.
			if candidate.Ciphertext.KeyID == "" {
				candidate.Ciphertext.KeyID = spelling
			}
			rewrap, err := s.rewrap(ctx, candidate, newKeyID)
			if err != nil {
				return result, err
			}
			if err = s.repo.RewrapSecretVersion(ctx, rewrap, actor.UserID); err != nil {
				if errors.Is(err, ErrConflict) {
					continue
				}
				return result, err
			}
			result.Rewrapped++
		}
	}
	for _, spelling := range oldSpellings {
		n, err := s.repo.CountVersionsByKey(ctx, spelling)
		if err != nil {
			return result, err
		}
		result.Remaining += n
	}
	return result, nil
}

// rewrap builds the v3 envelope of a stored version under newKeyID.
func (s *Service) rewrap(ctx context.Context, candidate RewrapCandidate, newKeyID string) (Rewrap, error) {
	old := candidate.Ciphertext
	if !supportedAAD(old.AADVersion) {
		return Rewrap{}, errUnsupportedAAD
	}
	dek, err := s.keys.Unwrap(ctx, old.KeyID, old.WrappedDEK, wrapAAD(candidate.Ref, old.AADVersion, old.KeyID, candidate.Purpose))
	if err != nil {
		return Rewrap{}, errors.New("secret key unwrap failed during key rotation")
	}
	defer wipe(dek)
	sealed := old.Value
	if old.AADVersion != aadVersionCurrent {
		plain, err := crypto.DecryptBytes(old.Value, dek, valueAAD(candidate.Ref, old.AADVersion, old.DataAADKeyID, candidate.Purpose))
		if err != nil {
			return Rewrap{}, errors.New("secret decryption failed during key rotation")
		}
		sealed, err = crypto.EncryptBytes(plain, dek, valueAAD(candidate.Ref, aadVersionCurrent, "", candidate.Purpose))
		wipe(plain)
		if err != nil {
			return Rewrap{}, errors.New("secret encryption failed during key rotation")
		}
	}
	wrapped, err := s.keys.Wrap(ctx, newKeyID, dek, wrapAAD(candidate.Ref, aadVersionCurrent, newKeyID, candidate.Purpose))
	if err != nil {
		return Rewrap{}, errors.New("secret key wrap failed during key rotation")
	}
	return Rewrap{Ref: candidate.Ref, OldKeyID: old.KeyID,
		Ciphertext: Ciphertext{KeyID: newKeyID, AADVersion: aadVersionCurrent, WrappedDEK: wrapped, Value: sealed}}, nil
}

// canonicalKeyID names a key with its provider prefix. Key IDs written
// before Phase 16 have none; they are always the built-in provider's.
func canonicalKeyID(id string) string {
	if strings.Contains(id, ":") {
		return id
	}
	return LocalKeyIDPrefix + id
}

// keyIDSpellings lists every stored form of a key ID: a local key may be
// stored bare (before Phase 16) or prefixed (after).
func keyIDSpellings(id string) []string {
	if bare, ok := strings.CutPrefix(id, LocalKeyIDPrefix); ok {
		return []string{id, bare}
	}
	if !strings.Contains(id, ":") {
		return []string{LocalKeyIDPrefix + id, id}
	}
	return []string{id}
}

// Resolve is intentionally not exposed by the HTTP or CLI management API.
// Runtime adapters receive this narrow interface and a named purpose.
func (s *Service) Resolve(ctx context.Context, request ResolutionRequest) ([]byte, error) {
	if ctx == nil || request.Ref.ID == "" || request.Ref.Version == 0 || !validPurpose(request.Purpose) ||
		request.WorkspaceID <= 0 || request.AccessProfileID == "" || request.AccessProfileRevision == 0 ||
		(request.WorkloadID != WorkloadControlManager && request.WorkloadID != WorkloadDispatcher) ||
		(request.WorkloadID == WorkloadControlManager && (request.HostID == "" || request.OperationID != "")) ||
		(request.WorkloadID == WorkloadDispatcher && (request.HostID == "" || request.OperationID == "")) {
		return nil, ErrInvalid
	}
	if err := s.authorizer.AuthorizeSecretResolution(ctx, request); err != nil {
		return nil, ErrUnauthorized
	}
	ref := request.Ref
	ref.WorkspaceID = request.WorkspaceID
	stored, err := s.repo.GetSecretVersion(ctx, ref)
	if err != nil {
		return nil, err
	}
	meta, err := s.repo.GetSecret(ctx, ref.WorkspaceID, ref.ID)
	if err != nil {
		return nil, err
	}
	if meta.Purpose != request.Purpose || systemPurpose(meta.Purpose) {
		return nil, ErrUnauthorized
	}
	return s.decrypt(ctx, ref, request.Purpose, stored)
}

// decrypt unwraps the data key through the provider and opens the value.
func (s *Service) decrypt(ctx context.Context, ref Ref, purpose Purpose, stored StoredVersion) ([]byte, error) {
	if !supportedAAD(stored.Ciphertext.AADVersion) {
		return nil, errUnsupportedAAD
	}
	if !s.keys.Owns(stored.Ciphertext.KeyID) {
		return nil, fmt.Errorf("%w: %s", ErrKeyUnavailable, stored.Ciphertext.KeyID)
	}
	dek, err := s.keys.Unwrap(ctx, stored.Ciphertext.KeyID, stored.Ciphertext.WrappedDEK,
		wrapAAD(ref, stored.Ciphertext.AADVersion, stored.Ciphertext.KeyID, purpose))
	if err != nil {
		return nil, errors.New("secret key unwrap failed")
	}
	plain, err := crypto.DecryptBytes(stored.Ciphertext.Value, dek,
		valueAAD(ref, stored.Ciphertext.AADVersion, stored.Ciphertext.DataAADKeyID, purpose))
	wipe(dek)
	if err != nil {
		return nil, errors.New("secret decryption failed")
	}
	return plain, nil
}

// CreateSystem stores a secret the controller itself owns (a system
// purpose such as PurposeAgentSigning), with the same envelope and key
// provider as every other secret. It is not reachable from the owner API.
// System secrets belong to the installation and live in the default workspace.
func (s *Service) CreateSystem(ctx context.Context, name string, purpose Purpose, value []byte) (Ref, error) {
	if ctx == nil || !systemPurpose(purpose) || name == "" || len(name) > 128 || len(value) == 0 || len(value) > 4096 {
		return Ref{}, ErrInvalid
	}
	idValue, err := resource.NewResourceID()
	if err != nil {
		return Ref{}, err
	}
	now := time.Now().UTC()
	meta := Metadata{ID: string(idValue), Name: name, Purpose: purpose, CurrentVersion: 1, CreatedAt: now, UpdatedAt: now}
	ref := Ref{ID: meta.ID, Version: 1, WorkspaceID: domain.DefaultWorkspaceID}
	stored, err := s.encrypt(ctx, ref, 0, string(value), purpose, now)
	if err != nil {
		return Ref{}, err
	}
	if err := s.repo.CreateSecret(ctx, meta, stored); err != nil {
		return Ref{}, err
	}
	return ref, nil
}

// RetireSystem retires a system secret created by CreateSystem that nothing
// refers to (for example after the record that was to point at it could not
// be written). It checks the purpose, so it cannot retire an owner's secret.
func (s *Service) RetireSystem(ctx context.Context, ref Ref, purpose Purpose) error {
	if ctx == nil || ref.ID == "" || !systemPurpose(purpose) {
		return ErrInvalid
	}
	meta, err := s.repo.GetSecret(ctx, domain.DefaultWorkspaceID, ref.ID)
	if err != nil {
		return err
	}
	if meta.Purpose != purpose {
		return ErrUnauthorized
	}
	return s.repo.RetireSecret(ctx, domain.DefaultWorkspaceID, ref.ID, 0)
}

// ResolveSystem reads a system secret created by CreateSystem.
func (s *Service) ResolveSystem(ctx context.Context, ref Ref, purpose Purpose) ([]byte, error) {
	if ctx == nil || ref.ID == "" || ref.Version == 0 || !systemPurpose(purpose) {
		return nil, ErrInvalid
	}
	ref.WorkspaceID = domain.DefaultWorkspaceID
	meta, err := s.repo.GetSecret(ctx, ref.WorkspaceID, ref.ID)
	if err != nil {
		return nil, err
	}
	if meta.Purpose != purpose {
		return nil, ErrUnauthorized
	}
	stored, err := s.repo.GetSecretVersion(ctx, ref)
	if err != nil {
		return nil, err
	}
	return s.decrypt(ctx, ref, purpose, stored)
}

func (s *Service) encrypt(ctx context.Context, ref Ref, actor int, value string, purpose Purpose, now time.Time) (StoredVersion, error) {
	keyID, err := s.keys.CurrentKeyID(ctx)
	if err != nil || keyID == "" {
		return StoredVersion{}, ErrKeyUnavailable
	}
	dek := make([]byte, 32)
	if _, err = io.ReadFull(s.random, dek); err != nil {
		return StoredVersion{}, err
	}
	defer func() {
		wipe(dek)
	}()
	wrapped, err := s.keys.Wrap(ctx, keyID, dek, wrapAAD(ref, aadVersionCurrent, keyID, purpose))
	if err != nil {
		return StoredVersion{}, fmt.Errorf("%w: %w", ErrKeyUnavailable, err)
	}
	sealed, err := crypto.EncryptBytes([]byte(value), dek, valueAAD(ref, aadVersionCurrent, "", purpose))
	if err != nil {
		return StoredVersion{}, err
	}
	return StoredVersion{Version: Version{Ref: ref, CreatedAt: now, CreatedBy: actor}, Ciphertext: Ciphertext{KeyID: keyID, AADVersion: aadVersionCurrent, WrappedDEK: wrapped, Value: sealed}}, nil
}

func wipe(value []byte) {
	for i := range value {
		value[i] = 0
	}
}

func authorize(p domain.Principal) error {
	if p.UserID <= 0 || p.WorkspaceID <= 0 || p.Role != domain.RoleOwner || p.APITokenID != 0 {
		return ErrUnauthorized
	}
	return nil
}
func validateInput(in Input) error {
	if len(strings.TrimSpace(in.Name)) < 1 || len(in.Name) > 128 || len(in.Description) > 512 || len(in.Value) == 0 || len(in.Value) > 1<<20 {
		return ErrInvalid
	}
	if !validPurpose(in.Purpose) {
		return ErrInvalid
	}
	return nil
}
func validPurpose(p Purpose) bool {
	return p == PurposeSSHCredential || p == PurposeOperation || p == PurposeConfiguration || p == PurposeConfigurationItem
}

// AAD versions of a stored envelope. v1 binds the key ID into the value, v2
// dropped it so a rewrap could leave the value alone, and v3 adds the
// workspace to both the wrapped data key and the value. New writes use v3.
const aadVersionCurrent = 3

var errUnsupportedAAD = errors.New("unsupported secret ciphertext AAD version")

func supportedAAD(version int) bool { return version >= 1 && version <= aadVersionCurrent }

// wrapAAD binds a wrapped data key. v1 and v2 rows share one form.
func wrapAAD(ref Ref, aadVersion int, keyID string, purpose Purpose) []byte {
	if aadVersion < 3 {
		return fmt.Appendf(nil, "dek:machinarchy/secret/v1/%s/%d/%s/%s", ref.ID, ref.Version, keyID, purpose)
	}
	return fmt.Appendf(nil, "dek:machinarchy/secret/v3/%d/%s/%d/%s/%s", ref.WorkspaceID, ref.ID, ref.Version, keyID, purpose)
}

// valueAAD binds a sealed value; dataAADKeyID is used by v1 rows only.
func valueAAD(ref Ref, aadVersion int, dataAADKeyID string, purpose Purpose) []byte {
	switch aadVersion {
	case 1:
		return fmt.Appendf(nil, "value:machinarchy/secret/v1/%s/%d/%s/%s", ref.ID, ref.Version, dataAADKeyID, purpose)
	case 2:
		return fmt.Appendf(nil, "value:machinarchy/secret/value/v2/%s/%d/%s", ref.ID, ref.Version, purpose)
	default:
		return fmt.Appendf(nil, "value:machinarchy/secret/value/v3/%d/%s/%d/%s", ref.WorkspaceID, ref.ID, ref.Version, purpose)
	}
}
