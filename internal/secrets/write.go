package secrets

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func (s *Service) Create(ctx context.Context, actor domain.Principal, input Input) (Metadata, error) {
	idValue, err := resource.NewResourceID()
	if err != nil {
		return Metadata{}, err
	}
	meta, _, err := s.create(ctx, actor, string(idValue), input, publicKey{})
	return meta, err
}

// create stores a new secret under id. pub is empty unless the value is a key
// Machinarchy generated (ADR-108).
func (s *Service) create(ctx context.Context, actor domain.Principal, id string, input Input, pub publicKey) (Metadata, Version, error) {
	if err := authorize(actor); err != nil {
		return Metadata{}, Version{}, err
	}
	if err := validateInput(input); err != nil {
		return Metadata{}, Version{}, err
	}
	if input.Purpose == PurposeSSHCredential {
		if err := checkSSHKey(input.Value); err != nil {
			return Metadata{}, Version{}, err
		}
	}
	now := time.Now().UTC()
	meta := Metadata{ID: id, Name: strings.TrimSpace(input.Name), Description: strings.TrimSpace(input.Description), Purpose: input.Purpose, CurrentVersion: 1, CreatedAt: now, UpdatedAt: now}
	stored, err := s.encrypt(ctx, Ref{ID: meta.ID, Version: 1, WorkspaceID: actor.WorkspaceID}, actor.UserID, input.Value, input.Purpose, now)
	if err != nil {
		return Metadata{}, Version{}, err
	}
	stored.PublicKey, stored.Fingerprint = pub.line, pub.fingerprint
	if err = s.repo.CreateSecret(ctx, meta, stored); err != nil {
		return Metadata{}, Version{}, s.adviseOnTakenName(ctx, actor, err)
	}
	return meta, stored.Version, nil
}

// adviseOnTakenName keeps the advice to delete the holder of a name only when
// no access entry or unfinished run pins any of its versions, because retiring
// a secret does not check. Anything unknown drops the advice.
func (s *Service) adviseOnTakenName(ctx context.Context, actor domain.Principal, err error) error {
	var taken *NameTakenError
	if !errors.As(err, &taken) {
		return err
	}
	if s.pins == nil {
		return ErrNameTaken
	}
	versions, listErr := s.repo.ListSecretVersions(ctx, actor.WorkspaceID, taken.ID)
	if listErr != nil {
		return ErrNameTaken
	}
	for _, version := range versions {
		pins, pinErr := s.pins.SecretVersionPins(ctx, version.Ref)
		if pinErr != nil || len(pins) > 0 {
			return ErrNameTaken
		}
	}
	return err
}

func (s *Service) Rotate(ctx context.Context, actor domain.Principal, id string, expected uint64, input Input) (Metadata, error) {
	meta, _, err := s.rotate(ctx, actor, id, expected, input, publicKey{}, nil)
	return meta, err
}

// rotate appends a version. generate, when set, makes the value from the
// secret's ID once the secret is known to be a rotatable SSH credential.
func (s *Service) rotate(ctx context.Context, actor domain.Principal, id string, expected uint64, input Input, pub publicKey, generate func(secretID string) (string, publicKey, error)) (Metadata, Version, error) {
	if err := authorize(actor); err != nil {
		return Metadata{}, Version{}, err
	}
	meta, err := s.repo.GetSecret(ctx, actor.WorkspaceID, id)
	if err != nil {
		return Metadata{}, Version{}, err
	}
	if meta.RetiredAt != nil {
		return Metadata{}, Version{}, ErrNotFound
	}
	if systemPurpose(meta.Purpose) {
		return Metadata{}, Version{}, ErrInvalid // rotated through the agent signing-key actions
	}
	if expected != meta.CurrentVersion {
		return Metadata{}, Version{}, ErrConflict
	}
	if generate != nil {
		if meta.Purpose != PurposeSSHCredential {
			return Metadata{}, Version{}, ErrInvalid
		}
		if input.Value, pub, err = generate(id); err != nil {
			return Metadata{}, Version{}, err
		}
	}
	// A rotation changes only the value; name and purpose stay the secret's.
	input.Name, input.Purpose = meta.Name, meta.Purpose
	if err := validateInput(input); err != nil {
		return Metadata{}, Version{}, err
	}
	if meta.Purpose == PurposeSSHCredential {
		if err := checkSSHKey(input.Value); err != nil {
			return Metadata{}, Version{}, err
		}
	}
	now := time.Now().UTC()
	stored, err := s.encrypt(ctx, Ref{ID: id, Version: expected + 1, WorkspaceID: actor.WorkspaceID}, actor.UserID, input.Value, meta.Purpose, now)
	if err != nil {
		return Metadata{}, Version{}, err
	}
	stored.PublicKey, stored.Fingerprint = pub.line, pub.fingerprint
	if err = s.repo.AppendSecretVersion(ctx, id, expected, stored); err != nil {
		return Metadata{}, Version{}, err
	}
	// The returned value is re-read so the DB remains authoritative if a
	// concurrent rotation won.
	meta, err = s.repo.GetSecret(ctx, actor.WorkspaceID, id)
	return meta, stored.Version, err
}
