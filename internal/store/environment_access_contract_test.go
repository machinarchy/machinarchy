package store_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// testEnvironmentAccess: the default access entry of an environment is kept,
// audited, belongs to the same workspace, and holds its entry.
func testEnvironmentAccess(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws, elsewhere := f.newWorkspace(t, "default-access"), f.newWorkspace(t, "default-access-elsewhere")
	entry := func(workspace domain.WorkspaceID, name string) (string, resource.AccessProfileSpec) {
		t.Helper()
		profile, first, err := resource.NewAccessProfile(workspace, name, "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Username: "deploy",
			Authentication: resource.AuthenticationPrivateKey, Credential: resource.SecretReference{ID: "secret-" + name, Version: 1}, Enabled: true}, 1, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		if err := f.stores.ResourceProfiles.CreateAccessProfile(ctx, profile, first); err != nil {
			t.Fatal(err)
		}
		return string(profile.ID), first.Spec
	}
	deploy, spec := entry(ws, "deploy")
	foreign, _ := entry(elsewhere, "foreign")

	made := &domain.Environment{WorkspaceID: ws, Name: "made", AccessProfileID: deploy}
	if err := f.stores.Environments.CreateEnvironment(ctx, made); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Environments.CreateEnvironment(ctx, &domain.Environment{WorkspaceID: ws, Name: "never", AccessProfileID: foreign}); !errors.Is(err, domain.ErrDefaultAccessGone) {
		t.Fatalf("create with an entry of another workspace = %v", err)
	}
	for _, environment := range f.environmentList(t, ws) {
		if environment.Name == "never" {
			t.Error("a refused environment was kept")
		}
	}

	set := func(id *string) (*domain.Environment, error) {
		return f.stores.Environments.UpdateEnvironment(ctx, domain.EnvironmentChange{ID: made.ID, WorkspaceID: ws, Name: "made", AccessProfileID: id})
	}
	unknown, none := "nope", ""
	for _, id := range []*string{&foreign, &unknown} {
		if _, err := set(id); !errors.Is(err, domain.ErrDefaultAccessGone) {
			t.Errorf("set %q = %v", *id, err)
		}
	}
	if got, err := set(nil); err != nil || got.AccessProfileID != deploy {
		t.Errorf("a change that does not name it = %+v, %v", got, err)
	}

	profiles := f.stores.ResourceProfiles
	if err := profiles.DeleteAccessProfile(ctx, ws, resource.ID(deploy), 1, time.Now()); !errors.Is(err, resource.ErrDefaultAccessInUse) {
		t.Errorf("delete a default = %v", err)
	}
	update := func(authentication resource.AuthenticationMethod) error {
		spec.Authentication = authentication
		_, err := profiles.UpdateAccessProfile(ctx, resource.UpdateAccessProfileCommand{WorkspaceID: ws, ID: resource.ID(deploy), ExpectedRevision: 1, Spec: spec, ActorID: 1, Now: time.Now()})
		return err
	}
	if err := update(resource.AuthenticationPassword); !errors.Is(err, resource.ErrDefaultAccessNeedsKey) {
		t.Errorf("a password for a default = %v", err)
	}

	for range 2 { // the second time changes nothing and says nothing
		if got, err := set(&none); err != nil || got.AccessProfileID != "" {
			t.Fatalf("take it away = %+v, %v", got, err)
		}
	}
	if stored, err := f.stores.Environments.GetEnvironmentByID(ctx, ws, made.ID); err != nil || stored.AccessProfileID != "" {
		t.Errorf("stored = %+v, %v", stored, err)
	}
	if events := actionEvents(t, f, ws, domain.AuditEnvironmentAccess); len(events) != 2 {
		t.Errorf("events = %+v, want one for the entry and one for none", events)
	}
	if err := update(resource.AuthenticationPassword); err != nil {
		t.Errorf("a password for an entry that is no default = %v", err)
	}
	if err := profiles.DeleteAccessProfile(ctx, ws, resource.ID(deploy), 1, time.Now()); err != nil {
		t.Errorf("delete = %v", err)
	}
	if _, err := set(&deploy); !errors.Is(err, domain.ErrDefaultAccessGone) {
		t.Errorf("an entry that was removed = %v", err)
	}
}
