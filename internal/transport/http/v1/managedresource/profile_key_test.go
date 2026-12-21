package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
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
