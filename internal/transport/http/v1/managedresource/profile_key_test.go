package managedresource_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// TestGenerateKeyRoutes covers ADR-108 over HTTP: owner only, the public key
// and fingerprint come back, no private key does, and misuse is a 400.
func TestGenerateKeyRoutes(t *testing.T) {
	f := newAPI(t)
	body := map[string]any{
		"name":        "gen",
		"generateKey": true,
		"spec": map[string]any{"connectorKind": "ssh", "enabled": true, "username": "deploy",
			"authenticationMethod": "private-key", "hostKeyPolicy": "approve"},
	}
	for _, role := range []domain.Role{domain.RoleOperator, domain.RoleReader} {
		f.expect(f.do(role, http.MethodPost, "/managed/access-profiles", body), http.StatusForbidden, string(role)+" generateKey")
	}
	f.expect(f.do("", http.MethodPost, "/managed/access-profiles", body), http.StatusUnauthorized, "anonymous generateKey")

	named := map[string]any{"name": "gen-named", "generateKey": true, "spec": map[string]any{"connectorKind": "ssh", "enabled": true,
		"username": "deploy", "authenticationMethod": "private-key", "hostKeyPolicy": "approve", "credential": map[string]any{"id": "x", "version": 1}}}
	f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", named), http.StatusBadRequest, "generateKey with a credential")

	created := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", body), http.StatusCreated, "generateKey")
	if pub, _ := created.body["publicKey"].(string); !strings.HasPrefix(pub, "ssh-ed25519 ") || created.body["fingerprint"] == "" {
		t.Fatalf("create response = %s", created.raw)
	}
	assertNoPrivateKey(t, created.raw)
	id, _ := created.body["id"].(string)
	path := "/managed/access-profiles/" + id

	read := f.expect(f.do(domain.RoleOwner, http.MethodGet, path, nil), http.StatusOK, "owner read")
	assertNoPrivateKey(t, read.raw)
	if seen := f.expect(f.do(domain.RoleReader, http.MethodGet, path, nil), http.StatusOK, "reader read"); strings.Contains(seen.raw, "ssh-ed25519") {
		t.Fatalf("reader sees the public key: %s", seen.raw)
	}

	rotate := path + "/rotate-credential"
	f.expect(f.do(domain.RoleOperator, http.MethodPost, rotate, map[string]any{"expectedRevision": 1, "generateKey": true}), http.StatusForbidden, "operator rotate")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, rotate, map[string]any{"expectedRevision": 1, "generateKey": true, "secretVersion": 1}), http.StatusBadRequest, "generateKey with secretVersion")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, rotate, map[string]any{"expectedRevision": 9, "generateKey": true}), http.StatusConflict, "stale revision")
	next := f.expect(f.do(domain.RoleOwner, http.MethodPost, rotate, map[string]any{"expectedRevision": 1, "generateKey": true}), http.StatusCreated, "rotate generateKey")
	if next.body["publicKey"] == created.body["publicKey"] || next.body["secretVersion"] != float64(2) {
		t.Fatalf("rotate response = %s", next.raw)
	}
	assertNoPrivateKey(t, next.raw)
}

func assertNoPrivateKey(t *testing.T, text string) {
	t.Helper()
	if strings.Contains(text, "PRIVATE KEY") || strings.Contains(text, "b3BlbnNzaC1rZXktdjE") {
		t.Fatalf("private key material in %.200s", text)
	}
}

// The key of a removed access entry stays stored: the same name is a 409 that
// says so, never a 500 and never the old key.
func TestGenerateKeyUnderRemovedName(t *testing.T) {
	f := newAPI(t)
	body := map[string]any{"name": "gone", "generateKey": true, "spec": map[string]any{"connectorKind": "ssh", "enabled": true,
		"username": "deploy", "authenticationMethod": "private-key", "hostKeyPolicy": "approve"}}
	created := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", body), http.StatusCreated, "first")
	id, _ := created.body["id"].(string)
	f.expect(f.do(domain.RoleOwner, http.MethodDelete, "/managed/access-profiles/"+id+"?revision=1", nil), http.StatusNoContent, "remove")
	again := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", body), http.StatusConflict, "same name")
	if again.body["code"] != "already_exists" || !strings.Contains(again.raw, "machinarchy secret delete ") {
		t.Fatalf("same name = %s", again.raw)
	}

	// Following the advice works: the removed entry gives its name up too.
	_, after, _ := strings.Cut(again.raw, "machinarchy secret delete ")
	secretID, _, _ := strings.Cut(after, "'")
	if err := f.stores.Secrets.RetireSecret(context.Background(), 1, secretID, 1); err != nil {
		t.Fatalf("retire %q: %v", secretID, err)
	}
	renewed := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", body), http.StatusCreated, "after retiring the key")
	if renewed.body["id"] == id || renewed.body["name"] != "gone" || renewed.body["publicKey"] == created.body["publicKey"] {
		t.Fatalf("renewed entry = %s", renewed.raw)
	}
	old, err := f.stores.ResourceProfiles.GetAccessProfile(context.Background(), 1, resource.ID(id))
	if err != nil || old.DeletedAt == nil || old.Name == "gone" {
		t.Fatalf("removed entry = %+v, %v", old, err)
	}

	// A live entry keeps its name.
	bound, err := f.stores.ResourceProfiles.GetAccessProfileRevision(context.Background(), 1, f.profile.ID, 1)
	if err != nil {
		t.Fatal(err)
	}
	live := map[string]any{"name": "deploy", "spec": map[string]any{"connectorKind": "ssh", "enabled": true, "username": "deploy",
		"authenticationMethod": "password", "hostKeyPolicy": "approve",
		"credential": map[string]any{"id": bound.Spec.Credential.ID, "version": 1}}}
	taken := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/access-profiles", live), http.StatusConflict, "name of a live entry")
	if taken.body["code"] != "already_exists" {
		t.Fatalf("live duplicate = %s", taken.raw)
	}
}
