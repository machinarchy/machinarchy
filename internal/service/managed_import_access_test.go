package service

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/secrets"
)

// An owner gives an environment the access entry of its new hosts (ADR-128 §7).
func TestDefaultAccessIsForOwners(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newEnvFixture(t)
	key := importProfile(t, f.managedFixture, "deploy")
	ownerToken := f.owner
	ownerToken.APITokenID = 7
	for name, principal := range map[string]domain.Principal{"operator": f.operator, "reader": f.reader, "operator of staging": f.member, "token of an owner": ownerToken} {
		for _, id := range []string{string(key), "", "nope"} {
			if err := f.service.CheckDefaultAccess(ctx, principal, id); !errors.Is(err, ErrAccessProfileOwnerRequired) {
				t.Errorf("%s with %q = %v", name, id, err)
			}
		}
	}
	for _, id := range []string{string(key), ""} {
		if err := f.service.CheckDefaultAccess(ctx, f.owner, id); err != nil {
			t.Errorf("an owner with %q = %v", id, err)
		}
	}
	if err := f.service.CheckDefaultAccess(ctx, f.owner, "nope"); !errors.Is(err, resource.ErrAccessProfileNotFound) {
		t.Errorf("an entry that is not there = %v", err)
	}

	secret, err := f.secrets.Create(ctx, f.owner, secrets.Input{Name: "a-password", Purpose: secrets.PurposeSSHCredential, Value: "text"})
	if err != nil {
		t.Fatal(err)
	}
	password := resource.AccessProfileSpec{Connector: resource.ConnectorSSH, Authentication: resource.AuthenticationPassword, Username: "deploy",
		Enabled: true, Credential: resource.SecretReference{ID: secret.ID, Version: 1}}
	profile, err := f.service.CreateAccessProfile(ctx, f.owner, "by-password", "", password)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.CheckDefaultAccess(ctx, f.owner, string(profile.ID)); !errors.Is(err, resource.ErrDefaultAccessNeedsKey) {
		t.Errorf("an entry with a password = %v", err)
	}

	// An entry that is a default cannot become one with a password, nor go.
	setDefaultAccess(t, f.managedFixture, f.staging, key)
	if _, err := f.service.UpdateAccessProfile(ctx, f.owner, key, 1, password); !errors.Is(err, resource.ErrDefaultAccessNeedsKey) {
		t.Errorf("a password for a default = %v", err)
	}
	if err := f.service.DeleteAccessProfile(ctx, f.owner, key); !errors.Is(err, resource.ErrDefaultAccessInUse) {
		t.Errorf("remove a default = %v", err)
	}
	setDefaultAccess(t, f.managedFixture, f.staging, "")
	if err := f.service.DeleteAccessProfile(ctx, f.owner, key); err != nil {
		t.Errorf("remove an entry that was a default = %v", err)
	}
}

func setDefaultAccess(t *testing.T, f *managedFixture, environment *domain.Environment, id resource.ID) {
	t.Helper()
	profile := string(id)
	if _, err := f.stores.Environments.UpdateEnvironment(context.Background(), domain.EnvironmentChange{ID: environment.ID,
		WorkspaceID: environment.WorkspaceID, Name: environment.Name, AccessProfileID: &profile}); err != nil {
		t.Fatal(err)
	}
}

func TestImportGivesTheDefaultAccess(t *testing.T) {
	t.Parallel()
	f := newEnvFixture(t)
	deploy, other := importProfile(t, f.managedFixture, "deploy"), importProfile(t, f.managedFixture, "other")
	accessOf := func(name string) resource.ID {
		host, err := f.service.GetHost(context.Background(), f.owner, hostIDNamed(t, f.managedFixture, name))
		if err != nil {
			t.Fatal(err)
		}
		return host.Spec.AccessProfileID
	}
	before := oneFile("name: old\nhosts: [{name: old, address: 192.0.2.50, env: staging}]\n")
	mustImport(t, f.managedFixture, f.operator, before)
	setDefaultAccess(t, f.managedFixture, f.staging, deploy)

	// A token that imports brings a host with the entry, and the list says so.
	token := f.operator
	token.APITokenID = 9
	text := `name: x
hosts:
  - {name: gets, address: 192.0.2.51, env: staging}
  - {name: none, address: 192.0.2.52, env: staging, access: none}
  - {name: elsewhere, address: 192.0.2.53, env: production}
`
	list := mustImport(t, f.managedFixture, token, oneFile(text))
	if !slices.Contains(list.Lines[0].What, "access deploy, the default of staging") || strings.Contains(strings.Join(list.Lines[1].What, " "), "access") {
		t.Errorf("lines = %+v", list.Lines)
	}
	for name, want := range map[string]resource.ID{"gets": deploy, "none": "", "elsewhere": "", "old": ""} {
		if got := accessOf(name); got != want {
			t.Errorf("access of %s = %q, want %q", name, got, want)
		}
	}

	// What exists stays, whatever the default becomes.
	setDefaultAccess(t, f.managedFixture, f.staging, other)
	mustImport(t, f.managedFixture, token, oneFile(text))
	mustImport(t, f.managedFixture, f.owner, before)
	if accessOf("gets") != deploy || accessOf("old") != "" {
		t.Errorf("hosts that exist changed: %q %q", accessOf("gets"), accessOf("old"))
	}
	// An owner may still name another one.
	mustImport(t, f.managedFixture, f.owner, oneFile("name: named\nhosts: [{name: named, address: 192.0.2.54, env: staging, access: deploy}]\n"))
	if got := accessOf("named"); got != deploy {
		t.Errorf("access of named = %q", got)
	}

	// A default that changes after the list is a new list.
	next := oneFile("name: y\nhosts: [{name: late, address: 192.0.2.55, env: staging}]\n")
	next.ValidateOnly = true
	next.ExpectHash = mustImport(t, f.managedFixture, token, next).Hash
	next.ValidateOnly = false
	setDefaultAccess(t, f.managedFixture, f.staging, deploy)
	if _, err := f.service.Import(context.Background(), token, next); err == nil {
		t.Error("an import saved another access entry than its list named")
	}
}
