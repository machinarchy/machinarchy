package secrets_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/secrets"
)

// TestGeneratedSSHKey covers ADR-108 at the secret store: the private key is
// sealed and resolves only through the authorizer, the public half is stored
// with the version, and nothing but an owner's SSH credential can generate.
func TestGeneratedSSHKey(t *testing.T) {
	ctx := context.Background()
	s := service(t, repository(t), &secrets.LocalProvider{KeyID: "kek-a", Key: keyA}, allowAll{})

	if _, err := s.GenerateSSHKey(ctx, reader, "k", ""); !errors.Is(err, secrets.ErrUnauthorized) {
		t.Fatalf("reader generate = %v", err)
	}
	key, err := s.GenerateSSHKey(ctx, owner, "k", "")
	if err != nil {
		t.Fatal(err)
	}
	pub, comment, _, _, err := ssh.ParseAuthorizedKey([]byte(key.PublicKey))
	if err != nil || pub.Type() != ssh.KeyAlgoED25519 || comment != "machinarchy-"+key.Secret.ID {
		t.Fatalf("public key %q, comment %q: %v", key.PublicKey, comment, err)
	}
	private, err := resolve(s, secrets.Ref{ID: key.Secret.ID, Version: key.Version, WorkspaceID: 1})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil || ssh.FingerprintSHA256(signer.PublicKey()) != key.Fingerprint {
		t.Fatalf("sealed key does not match: %v", err)
	}
	if strings.Contains(key.PublicKey, "PRIVATE") {
		t.Fatal("public key field carries private material")
	}

	next, err := s.RotateGeneratedSSHKey(ctx, owner, key.Secret.ID, 1)
	if err != nil || next.Version != 2 || next.PublicKey == key.PublicKey {
		t.Fatalf("rotate = %+v, %v", next, err)
	}
	if _, err = s.RotateGeneratedSSHKey(ctx, owner, key.Secret.ID, 1); !errors.Is(err, secrets.ErrConflict) {
		t.Fatalf("stale rotate = %v", err)
	}
	if _, err = s.RotateGeneratedSSHKey(ctx, reader, key.Secret.ID, 2); !errors.Is(err, secrets.ErrUnauthorized) {
		t.Fatalf("reader rotate = %v", err)
	}
	// Only an SSH credential takes a generated key.
	other, err := s.Create(ctx, owner, secrets.Input{Name: "op", Purpose: secrets.PurposeOperation, Value: "v"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.RotateGeneratedSSHKey(ctx, owner, other.ID, 1); !errors.Is(err, secrets.ErrInvalid) {
		t.Fatalf("generate into an operation secret = %v", err)
	}
	// The listing carries the public half and no value.
	versions, err := s.Versions(ctx, owner, key.Secret.ID)
	if err != nil || len(versions) != 2 || versions[0].PublicKey != next.PublicKey || versions[1].Fingerprint != key.Fingerprint {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	line, fingerprint, err := secrets.PublicKeyOf(versions, 1)
	if err != nil || line != key.PublicKey || fingerprint != key.Fingerprint {
		t.Fatalf("PublicKeyOf = %q %q %v", line, fingerprint, err)
	}
	// An uploaded key carries no public half.
	if _, _, err = secrets.PublicKeyOf([]secrets.Version{{Ref: secrets.Ref{ID: "u", Version: 1}}}, 1); err == nil {
		t.Fatal("an uploaded version reported a public key")
	}
}

func privateKeyPEM(t *testing.T, passphrase string) string {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	var block *pem.Block
	if passphrase == "" {
		block, err = ssh.MarshalPrivateKey(priv, "test")
	} else {
		block, err = ssh.MarshalPrivateKeyWithPassphrase(priv, "test", []byte(passphrase))
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(block))
}

// TestSSHCredentialRefusesUnusableKeys: a key with a passphrase, or a damaged
// one, is refused when it is saved, with a message that names the cause and
// repeats nothing of the key; a plain key and a password are stored.
func TestSSHCredentialRefusesUnusableKeys(t *testing.T) {
	ctx := context.Background()
	s := service(t, repository(t), &secrets.LocalProvider{KeyID: "kek-a", Key: keyA}, allowAll{})
	plain := privateKeyPEM(t, "")
	encrypted := privateKeyPEM(t, "marker-passphrase-9137")
	lines := strings.Split(plain, "\n")
	damaged := strings.Join(append(append([]string{}, lines[:2]...), "AAAAdamaged-body-marker"), "\n") + "\n-----END OPENSSH PRIVATE KEY-----\n"
	truncated := plain[:len(plain)/2]

	n := 0
	create := func(value string) error {
		n++
		_, err := s.Create(ctx, owner, secrets.Input{Name: fmt.Sprintf("k%d", n), Purpose: secrets.PurposeSSHCredential, Value: value})
		return err
	}
	for name, tc := range map[string]struct {
		value string
		want  error
	}{"passphrase": {encrypted, secrets.ErrKeyPassphrase}, "damaged": {damaged, secrets.ErrKeyUnreadable}, "truncated": {truncated, secrets.ErrKeyUnreadable}} {
		err := create(tc.value)
		if !errors.Is(err, tc.want) || !errors.Is(err, secrets.ErrInvalid) {
			t.Fatalf("%s = %v, want %v and ErrInvalid", name, err, tc.want)
		}
		for _, secret := range []string{"marker-passphrase-9137", "damaged-body-marker", lines[2]} {
			if strings.Contains(err.Error(), secret) {
				t.Fatalf("%s: error repeats key material: %v", name, err)
			}
		}
	}
	if err := secrets.ErrKeyPassphrase; !strings.Contains(err.Error(), "passphrase") || !strings.Contains(err.Error(), "--generate-key") {
		t.Fatalf("passphrase message = %q", err)
	}
	if err := create(plain); err != nil {
		t.Fatalf("plain key refused: %v", err)
	}
	if err := create("a password"); err != nil {
		t.Fatalf("password refused: %v", err)
	}

	// A rotation is checked the same way; the other purposes are not.
	meta, err := s.Create(ctx, owner, secrets.Input{Name: "r", Purpose: secrets.PurposeSSHCredential, Value: plain})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Rotate(ctx, owner, meta.ID, 1, secrets.Input{Value: encrypted}); !errors.Is(err, secrets.ErrKeyPassphrase) {
		t.Fatalf("rotate to encrypted key = %v", err)
	}
	if _, err = s.Create(ctx, owner, secrets.Input{Name: "op", Purpose: secrets.PurposeOperation, Value: "PRIVATE KEY text"}); err != nil {
		t.Fatalf("operation secret refused: %v", err)
	}
}
