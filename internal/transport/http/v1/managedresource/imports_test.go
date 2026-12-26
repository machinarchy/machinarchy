package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestImportRoute(t *testing.T) {
	t.Parallel()
	f := newAPI(t)
	body := func(text string, validateOnly bool) map[string]any {
		return map[string]any{"file": map[string]any{"name": "shop.yaml", "text": text}, "validateOnly": validateOnly}
	}
	right := "name: shop\nenvs: [{name: staging}]\nhosts: [{name: web-01, address: 192.0.2.1, env: staging, access: deploy}]\n"

	got := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", body(right, true))
	lines, _ := got.body["lines"].([]any)
	if got.status != http.StatusOK || len(lines) != 2 || got.body["hash"] == "" {
		t.Fatalf("list = %d %s", got.status, got.raw)
	}
	if hosts := f.do(domain.RoleOwner, http.MethodGet, "/managed/hosts?name=web-01", nil); strings.Contains(hosts.raw, "192.0.2.1:22") {
		t.Errorf("the list saved a host: %s", hosts.raw)
	}
	if got := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", body(right, false)); got.status != http.StatusBadRequest || !strings.Contains(got.raw, "validateOnly") {
		t.Errorf("a save = %d %s", got.status, got.raw)
	}

	wrong := "name: shop\nhosts:\n  - {name: web-01, adddress: 192.0.2.1, env: stagin, access: deplo}\n"
	got = f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", body(wrong, true))
	mistakes, _ := got.body["mistakes"].([]any)
	if got.status != http.StatusBadRequest || got.body["code"] != "invalid_request" || len(mistakes) < 2 {
		t.Fatalf("mistakes = %d %s", got.status, got.raw)
	}
	first := mistakes[0].(map[string]any)
	if first["file"] != "shop.yaml" || first["line"] != float64(3) {
		t.Errorf("first = %v", first)
	}
	if got := f.do(domain.RoleReader, http.MethodPost, "/managed/imports", body(right, true)); got.status != http.StatusForbidden {
		t.Errorf("a reader = %d %s", got.status, got.raw)
	}
}
