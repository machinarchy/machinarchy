package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// TestCredentialRotation covers ADR-064: repointing a profile at another
// secret version, the chained audit event, and refusing to retire a version
// that is still pinned.
func TestCredentialRotation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newManagedFixture(t)
	f.secrets.SetPinChecker(f.stores.ResourceProfiles.(secrets.PinChecker))
	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "rot-key", Purpose: secrets.PurposeSSHCredential, Value: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	spec := resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Authentication: resource.AuthenticationPrivateKey,
		Username: "deploy", Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}}
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "rot", "", spec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.secrets.Rotate(ctx, f.owner, secret.ID, 1, secrets.Input{Value: "v2"}); err != nil {
		t.Fatal(err)
	}

	// Negative: only an owner rotates; a stale revision conflicts; unknown versions are refused.
	if _, err = f.service.RotateAccessProfileCredential(ctx, f.operator, profile.ID, 1, 0); !errors.Is(err, ErrAccessProfileOwnerRequired) {
		t.Fatalf("operator rotation = %v", err)
	}
	if _, err = f.service.RotateAccessProfileCredential(ctx, f.owner, profile.ID, 9, 0); !errors.Is(err, resource.ErrConflict) {
		t.Fatalf("stale revision = %v", err)
	}
	if _, err = f.service.RotateAccessProfileCredential(ctx, f.owner, profile.ID, 1, 7); err == nil {
		t.Fatal("rotation to a missing version succeeded")
	}

	// Pinned versions cannot be retired; the current secret version never can.
	ref1 := secrets.Ref{ID: secret.ID, Version: 1}
	if err = f.secrets.RetireVersion(ctx, f.owner, ref1); !errors.Is(err, secrets.ErrVersionPinned) {
		t.Fatalf("retiring a pinned version = %v", err)
	}
	if err = f.secrets.RetireVersion(ctx, f.operator, ref1); !errors.Is(err, secrets.ErrUnauthorized) {
		t.Fatalf("operator retirement = %v", err)
	}

	revision, err := f.service.RotateAccessProfileCredential(ctx, f.owner, profile.ID, 1, 0)
	if err != nil || revision.Revision != 2 || revision.Spec.Credential.Version != 2 {
		t.Fatalf("rotation = %+v, %v", revision, err)
	}
	if err = f.secrets.RetireVersion(ctx, f.owner, secrets.Ref{ID: secret.ID, Version: 2}); !errors.Is(err, secrets.ErrConflict) {
		t.Fatalf("retiring the current version = %v", err)
	}
	// Revision 1 is history; only the current revision pins.
	if err = f.secrets.RetireVersion(ctx, f.owner, ref1); err != nil {
		t.Fatalf("retiring the old version = %v", err)
	}
	if _, err = f.service.RotateAccessProfileCredential(ctx, f.owner, profile.ID, 2, 1); err == nil {
		t.Fatal("rollback to a retired version succeeded")
	}

	events, err := f.stores.Audit.ListAuditEvents(ctx, f.owner.WorkspaceID, domain.AuditFilter{Action: domain.AuditAccessCredentialRotated})
	if err != nil || len(events) != 1 {
		t.Fatalf("rotation audit events = %v, %v", events, err)
	}
	details := string(mustJSON(t, events[0]))
	for _, want := range []string{secret.ID, "old_version", "new_version"} {
		if !strings.Contains(details, want) {
			t.Fatalf("audit event lacks %q: %s", want, details)
		}
	}
	if strings.Contains(details, "v1") || strings.Contains(details, "v2") && strings.Contains(details, "\"value\"") {
		t.Fatalf("audit event leaks a value: %s", details)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
