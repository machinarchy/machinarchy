package service

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

func sshProfileSpec() resource.AccessProfileSpec {
	return resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Authentication: resource.AuthenticationPrivateKey, Username: "deploy", Enabled: true}
}

// TestGeneratedKeyProfile covers ADR-108: a generated key is owned by the
// secret store, only the public half is returned, and every misuse is refused.
func TestGeneratedKeyProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)

	// Negative: owners only (a user's role, and an API token acting for an owner), no credential given
	// with generateKey, and no key for a password or agent profile.
	if _, err := f.service.CreateAccessProfileWithKey(ctx, f.operator, "gen", "", sshProfileSpec()); !errors.Is(err, ErrAccessProfileOwnerRequired) {
		t.Fatalf("operator generateKey = %v", err)
	}
	token := f.owner
	token.APITokenID = 7
	if _, err := f.service.CreateAccessProfileWithKey(ctx, token, "gen-token", "", sshProfileSpec()); err == nil {
		t.Fatal("an API token generated a key")
	}
	named := sshProfileSpec()
	named.Credential = resource.SecretReference{ID: "x", Version: 1}
	if _, err := f.service.CreateAccessProfileWithKey(ctx, f.owner, "gen-named", "", named); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("generateKey with a credential = %v", err)
	}
	password := sshProfileSpec()
	password.Authentication = resource.AuthenticationPassword
	if _, err := f.service.CreateAccessProfileWithKey(ctx, f.owner, "gen-pw", "", password); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("generateKey for a password profile = %v", err)
	}
	if _, err := f.service.CreateAccessProfileWithKey(ctx, f.owner, "gen-agent", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true}); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("generateKey for an agent profile = %v", err)
	}

	created, err := f.service.CreateAccessProfileWithKey(ctx, f.owner, "gen", "", sshProfileSpec())
	if err != nil {
		t.Fatal(err)
	}
	pub, _, _, rest, err := ssh.ParseAuthorizedKey([]byte(created.PublicKey))
	if err != nil || pub.Type() != ssh.KeyAlgoED25519 || len(rest) != 0 {
		t.Fatalf("public key %q: %v", created.PublicKey, err)
	}
	if created.Fingerprint != ssh.FingerprintSHA256(pub) {
		t.Fatalf("fingerprint %q does not match the key", created.Fingerprint)
	}
	view, err := f.service.GetAccessProfile(ctx, f.owner, created.ID)
	if err != nil || view.PublicKey != created.PublicKey || view.Fingerprint != created.Fingerprint {
		t.Fatalf("profile read = %+v, %v", view, err)
	}
	if !strings.HasSuffix(created.PublicKey, " machinarchy-"+view.Spec.Credential.ID) {
		t.Fatalf("comment is not the secret ID: %q", created.PublicKey)
	}
	// A reader of the inventory sees no key material at all.
	if seen, rerr := f.service.GetAccessProfile(ctx, f.reader, created.ID); rerr != nil || seen.PublicKey != "" {
		t.Fatalf("reader read = %+v, %v", seen, rerr)
	}

	// The private key is sealed: no metadata, version list, audit event or profile carries it.
	meta, err := f.secrets.Describe(ctx, f.owner, view.Spec.Credential.ID)
	if err != nil || meta.Purpose != secrets.PurposeSSHCredential || meta.CurrentVersion != 1 {
		t.Fatalf("secret = %+v, %v", meta, err)
	}
	versions, err := f.secrets.Versions(ctx, f.owner, meta.ID)
	if err != nil || len(versions) != 1 || versions[0].PublicKey != created.PublicKey {
		t.Fatalf("versions = %+v, %v", versions, err)
	}
	// The fixture refuses every resolution; a second service over the same store
	// and key opens the sealed key so the test can compare it with the public half.
	opener, err := secrets.New(f.stores.Secrets, &secrets.LocalProvider{KeyID: "k1", Key: bytes.Repeat([]byte{3}, 32)}, allowResolution{})
	if err != nil {
		t.Fatal(err)
	}
	private, err := opener.Resolve(ctx, secrets.ResolutionRequest{WorkloadID: secrets.WorkloadControlManager, Ref: secrets.Ref{ID: meta.ID, Version: 1, WorkspaceID: f.owner.WorkspaceID},
		Purpose: secrets.PurposeSSHCredential, WorkspaceID: f.owner.WorkspaceID, AccessProfileID: string(created.ID), AccessProfileRevision: 1, HostID: "h"})
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.ParsePrivateKey(private)
	if err != nil || ssh.FingerprintSHA256(signer.PublicKey()) != created.Fingerprint {
		t.Fatalf("sealed key does not match the public key: %v", err)
	}
	leaks := []string{string(mustJSON(t, created)), string(mustJSON(t, view)), string(mustJSON(t, meta)), string(mustJSON(t, versions))}
	events, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{})
	if err != nil {
		t.Fatal(err)
	}
	leaks = append(leaks, string(mustJSON(t, events)))
	for _, text := range leaks {
		if strings.Contains(text, "PRIVATE KEY") || strings.Contains(text, "b3BlbnNzaC1rZXktdjE") {
			t.Fatalf("private key material in output: %.200s", text)
		}
	}
	generated, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditSecretKeyGenerated})
	if err != nil || len(generated) != 1 || !strings.Contains(string(mustJSON(t, generated[0])), created.Fingerprint) {
		t.Fatalf("secret.key_generated events = %v, %v", generated, err)
	}

	// Rotation takes two steps: the new key is a new version and the profile does not move.
	if _, err = f.service.GenerateAccessProfileKey(ctx, f.operator, created.ID, 1); !errors.Is(err, ErrAccessProfileOwnerRequired) {
		t.Fatalf("operator key rotation = %v", err)
	}
	if _, err = f.service.GenerateAccessProfileKey(ctx, f.owner, created.ID, 9); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	next, err := f.service.GenerateAccessProfileKey(ctx, f.owner, created.ID, 1)
	if err != nil || next.SecretVersion != 2 || next.PublicKey == created.PublicKey {
		t.Fatalf("generated key = %+v, %v", next, err)
	}
	still, err := f.service.GetAccessProfile(ctx, f.owner, created.ID)
	if err != nil || still.CurrentRevision != 1 || still.Spec.Credential.Version != 1 {
		t.Fatalf("the profile moved: %+v, %v", still, err)
	}
	pinned, err := f.service.RotateAccessProfileCredential(ctx, f.owner, created.ID, 1, 2)
	if err != nil || pinned.Spec.Credential.Version != 2 {
		t.Fatalf("pin = %+v, %v", pinned, err)
	}
	moved, err := f.service.GetAccessProfile(ctx, f.owner, created.ID)
	if err != nil || moved.PublicKey != next.PublicKey {
		t.Fatalf("read after pinning = %+v, %v", moved, err)
	}
}

// TestGenerateKeyRefusesUploadedAndAgentProfiles: a profile whose secret holds
// an uploaded key can still get a generated version (a person may replace it),
// but an agent profile has nothing to rotate.
func TestGenerateKeyRefusesAgentProfile(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	agent, err := f.service.CreateAccessProfile(ctx, f.owner, "agent", "", resource.AccessProfileSpec{Connector: resource.ConnectorAgent, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.service.GenerateAccessProfileKey(ctx, f.owner, agent.ID, 1); !errors.Is(err, ErrCredentialRotationUnsupported) {
		t.Fatalf("agent key generation = %v", err)
	}
}

type allowResolution struct{}

func (allowResolution) AuthorizeSecretResolution(context.Context, secrets.ResolutionRequest) error {
	return nil
}

// TestGeneratedKeyIsRetiredWhenTheProfileFails: nothing keeps a generated key
// whose profile was never created (ADR-108 §1).
func TestGeneratedKeyIsRetiredWhenTheProfileFails(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	// The host CA is checked after the key exists, so this fails late.
	spec := sshProfileSpec()
	spec.HostCertificateAuthorities = []string{"not a certificate authority"}
	if _, err := f.service.CreateAccessProfileWithKey(ctx, f.owner, "late", "", spec); err == nil {
		t.Fatal("a profile with a bad host CA was created")
	}
	list, _, err := f.secrets.List(ctx, f.owner, "", 100)
	if err != nil || len(list) != 1 {
		t.Fatalf("secrets = %v, %v; want the one generated key", list, err)
	}
	if list[0].RetiredAt == nil {
		t.Fatal("the key of a profile that was never created is still live")
	}
}

// TestSecretFailureMapsInvalid: a secret store refusal of the request's shape
// reaches a client as an invalid request, not an unmapped error.
func TestSecretFailureMapsInvalid(t *testing.T) {
	t.Parallel()
	if err := secretFailure(secrets.ErrInvalid); !errors.Is(err, resource.ErrInvalidResource) {
		t.Fatalf("secretFailure(ErrInvalid) = %v", err)
	}
}
