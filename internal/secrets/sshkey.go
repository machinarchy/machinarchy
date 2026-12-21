package secrets

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// publicKey is the non-secret half of a generated key (ADR-108 §2).
type publicKey struct{ line, fingerprint string }

// keyComment is the only comment a generated key carries: never text a
// person typed (ADR-108 §2).
func keyComment(secretID string) string { return "machinarchy-" + secretID }

// newSSHKey makes an ed25519 key pair with the operating system's random
// source and no passphrase. It returns the private key as OpenSSH PEM, to be
// sealed and never shown, and the public key line and fingerprint.
func newSSHKey(secretID string) (string, publicKey, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", publicKey{}, fmt.Errorf("generate ssh key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(priv, keyComment(secretID))
	if err != nil {
		return "", publicKey{}, fmt.Errorf("encode ssh key: %w", err)
	}
	signer, err := ssh.NewPublicKey(pub)
	if err != nil {
		return "", publicKey{}, fmt.Errorf("encode ssh public key: %w", err)
	}
	line := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer))) + " " + keyComment(secretID)
	return string(pem.EncodeToMemory(block)), publicKey{line: line, fingerprint: ssh.FingerprintSHA256(signer)}, nil
}

// GeneratedKey is what a caller learns about a key Machinarchy made: the
// secret and its public half. The private key is in no field.
type GeneratedKey struct {
	Secret      Metadata
	Version     uint64
	PublicKey   string
	Fingerprint string
}

// GenerateSSHKey makes a new SSH credential secret whose version 1 is a
// generated ed25519 private key (ADR-108 §1). Only the public key comes back.
func (s *Service) GenerateSSHKey(ctx context.Context, actor domain.Principal, name, description string) (GeneratedKey, error) {
	idValue, err := resource.NewResourceID()
	if err != nil {
		return GeneratedKey{}, err
	}
	if err = authorize(actor); err != nil {
		return GeneratedKey{}, err
	}
	value, pub, err := newSSHKey(string(idValue))
	if err != nil {
		return GeneratedKey{}, err
	}
	meta, v, err := s.create(ctx, actor, string(idValue), Input{Name: name, Description: description, Purpose: PurposeSSHCredential, Value: value}, pub)
	if err != nil {
		return GeneratedKey{}, err
	}
	return GeneratedKey{Secret: meta, Version: v.Ref.Version, PublicKey: pub.line, Fingerprint: pub.fingerprint}, nil
}

// RotateGeneratedSSHKey appends a generated key as a new version of an SSH
// credential secret. Nothing is pinned to it yet (ADR-108 §3).
func (s *Service) RotateGeneratedSSHKey(ctx context.Context, actor domain.Principal, id string, expected uint64) (GeneratedKey, error) {
	meta, v, err := s.rotate(ctx, actor, id, expected, Input{}, publicKey{}, newSSHKey)
	if err != nil {
		return GeneratedKey{}, err
	}
	return GeneratedKey{Secret: meta, Version: v.Ref.Version, PublicKey: v.PublicKey, Fingerprint: v.Fingerprint}, nil
}

// keyError is a refusal of an SSH private key value. Its text is fixed and
// repeats nothing of the value, so it is safe to show to a caller. It is an
// ErrInvalid too.
type keyError struct{ msg string }

func (e *keyError) Error() string        { return e.msg }
func (e *keyError) Is(target error) bool { return target == ErrInvalid }

var (
	// ErrKeyPassphrase: the private key is encrypted, and the server has no
	// way to ask for the passphrase when it connects.
	ErrKeyPassphrase error = &keyError{"the SSH key has a passphrase, which Machinarchy cannot ask for when it connects; remove the passphrase from a copy (ssh-keygen -p -N \"\" -f COPY-OF-KEY) or let the server make a key (--generate-key)"}
	// ErrKeyUnreadable: the value looks like a private key but is damaged,
	// cut off or in a format the server cannot read.
	ErrKeyUnreadable error = &keyError{"the SSH key cannot be read: it looks damaged or cut off, or is in a format Machinarchy does not support; check that the whole private key file was sent, or let the server make a key (--generate-key)"}
)

// checkSSHKey refuses a value that looks like a private key but could never
// log in: one with a passphrase, or one that does not parse. Values without a
// PEM private key marker (a password) pass. The key is never repeated.
func checkSSHKey(value string) error {
	if !strings.Contains(value, "PRIVATE KEY") {
		return nil
	}
	_, err := ssh.ParseRawPrivateKey([]byte(value))
	var missing *ssh.PassphraseMissingError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &missing):
		return ErrKeyPassphrase
	}
	return ErrKeyUnreadable
}

var errNotGenerated = errors.New("secret version holds no generated key")

// PublicKeyOf returns the public key and fingerprint stored with one version
// of a secret, from the version list, without opening the secret.
func PublicKeyOf(versions []Version, version uint64) (line, fingerprint string, err error) {
	for _, v := range versions {
		if v.Ref.Version == version && v.PublicKey != "" {
			return v.PublicKey, v.Fingerprint, nil
		}
	}
	return "", "", errNotGenerated
}
