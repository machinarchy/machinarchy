package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// A secret name in use is refused with what to do next, on both engines; a
// retired secret gives its name up, and its value stays unreadable.
func testSecretNameReuse(t *testing.T, f *fixture) {
	ctx := context.Background()
	s, err := secrets.New(f.stores.Secrets, &secrets.LocalProvider{KeyID: "kek", Key: []byte("0123456789abcdef0123456789abcdef")}, allowResolution{})
	if err != nil {
		t.Fatal(err)
	}
	s.SetPinChecker(f.stores.ResourceProfiles)
	owner := domain.Principal{UserID: 1, WorkspaceID: domain.DefaultWorkspaceID, Role: domain.RoleOwner}
	outsider := domain.Principal{UserID: 1, WorkspaceID: f.newWorkspace(t, "secret-name-workspace"), Role: domain.RoleOwner}
	input := secrets.Input{Name: strings.Repeat("n", 128), Purpose: secrets.PurposeSSHCredential, Value: "old-value"}
	old, err := s.Create(ctx, owner, input)
	if err != nil {
		t.Fatal(err)
	}

	_, err = s.Create(ctx, owner, input)
	if !errors.Is(err, secrets.ErrNameTaken) || !strings.Contains(err.Error(), "machinarchy secret delete "+old.ID) {
		t.Fatalf("name in use: error = %v, want ErrNameTaken naming %s", err, old.ID)
	}
	// Retiring does not check configurations, so the advice asks the reader to.
	if !strings.Contains(err.Error(), "no configuration") {
		t.Fatalf("advice to delete = %v, want it to name configurations", err)
	}
	// Another workspace learns neither the ID nor a command it cannot run.
	_, err = s.Create(ctx, outsider, input)
	if !errors.Is(err, secrets.ErrNameTaken) || strings.Contains(err.Error(), old.ID) {
		t.Fatalf("name in use elsewhere: error = %v, want ErrNameTaken without the ID", err)
	}

	if err = s.Delete(ctx, owner, old.ID); err != nil {
		t.Fatal(err)
	}
	input.Value = "new-value"
	again, err := s.Create(ctx, owner, input)
	if err != nil {
		t.Fatalf("name of a retired secret: %v", err)
	}
	if again.ID == old.ID || again.Name != input.Name {
		t.Errorf("new secret = %s %q, want a new ID under the same name", again.ID, again.Name)
	}
	retired, err := s.Describe(ctx, owner, old.ID)
	if err != nil || retired.RetiredAt == nil || retired.Name == input.Name || len(retired.Name) > 128 {
		t.Errorf("retired secret = %+v, %v, want it renamed and still retired", retired, err)
	}
	if _, err = f.stores.Secrets.GetSecretVersion(ctx, secrets.Ref{ID: old.ID, Version: 1, WorkspaceID: owner.WorkspaceID}); !errors.Is(err, secrets.ErrNotFound) {
		t.Errorf("old value after the name was reused: error = %v, want ErrNotFound", err)
	}

	testAccessNameReuse(ctx, t, f, again)

	// A secret an access entry uses is never offered for deletion.
	_, err = s.Create(ctx, owner, input)
	if !errors.Is(err, secrets.ErrNameTaken) || strings.Contains(err.Error(), "secret delete") {
		t.Fatalf("name of a secret in use: error = %v, want no advice to delete it", err)
	}
}

// A removed access entry gives its name up; a live one keeps it.
func testAccessNameReuse(ctx context.Context, t *testing.T, f *fixture, secret secrets.Metadata) {
	t.Helper()
	create := func() (*resource.AccessProfile, error) {
		profile, revision, err := resource.NewAccessProfile(domain.DefaultWorkspaceID, "deploy", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
			Username: "deploy", Authentication: resource.AuthenticationPassword,
			Credential: resource.SecretReference{ID: secret.ID, Version: 1}, Enabled: true}, 1, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		return profile, f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, revision)
	}
	first, err := create()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = create(); !errors.Is(err, resource.ErrAlreadyExists) {
		t.Fatalf("name of a live entry: error = %v, want ErrAlreadyExists", err)
	}
	if err = f.stores.ResourceProfiles.DeleteAccessProfile(ctx, first.WorkspaceID, first.ID, 1, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if _, err = create(); err != nil {
		t.Fatalf("name of a removed entry: %v", err)
	}
}
