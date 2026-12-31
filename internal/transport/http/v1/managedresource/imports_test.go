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
		t.Errorf("a save without a list = %d %s", got.status, got.raw)
	}
	save := body(right, false)
	save["expectHash"] = "another list"
	if got := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", save); got.status != http.StatusConflict || got.body["code"] != "conflict" || got.body["list"] == nil {
		t.Errorf("another list = %d %s", got.status, got.raw)
	}
	save["expectHash"] = got.body["hash"]
	if got := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", save); got.status != http.StatusCreated || got.body["number"] != float64(1) {
		t.Fatalf("save = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports", nil); got.status != http.StatusOK || !strings.Contains(got.raw, `"name":"shop"`) {
		t.Errorf("imports = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports/shop", nil); got.status != http.StatusOK || !strings.Contains(got.raw, `"name":"web-01"`) {
		t.Errorf("import = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports/shop/numbers", nil); got.status != http.StatusOK || !strings.Contains(got.raw, `"new":2`) {
		t.Errorf("numbers = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports/shop/numbers/1", nil); got.status != http.StatusOK || got.body["textHidden"] != true || strings.Contains(got.raw, "192.0.2.1") {
		t.Errorf("a reader's number = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleOperator, http.MethodGet, "/managed/imports/shop/numbers/1", nil); got.status != http.StatusOK || !strings.Contains(got.raw, "192.0.2.1") {
		t.Errorf("an operator's number = %d %s", got.status, got.raw)
	}
	for path, want := range map[string]int{"/managed/imports/none": 404, "/managed/imports/shop/numbers/9": 404, "/managed/imports/shop/numbers/x": 400, "/managed/imports/shop/numbers?cursor=x": 400} {
		if got := f.do(domain.RoleOwner, http.MethodGet, path, nil); got.status != want {
			t.Errorf("%s = %d %s", path, got.status, got.raw)
		}
	}

	id := ""
	things, _ := f.do(domain.RoleReader, http.MethodGet, "/managed/imports/shop", nil).body["things"].([]any)
	for _, thing := range things {
		if one, _ := thing.(map[string]any); one["kind"] == "host" {
			id, _ = one["id"].(string)
		}
	}
	if id == "" {
		t.Fatalf("no host in %v", things)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports?kind=host&thing=nothing&thing="+id, nil); got.status != http.StatusOK || !strings.Contains(got.raw, `"name":"shop"`) || !strings.Contains(got.raw, `"holds":["`+id+`"]`) {
		t.Errorf("the import of a host = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodGet, "/managed/imports?kind=template&thing="+id, nil); got.status != http.StatusOK || !strings.Contains(got.raw, `"items":[]`) {
		t.Errorf("the ID of a host as a template = %d %s", got.status, got.raw)
	}
	many := "/managed/imports?kind=host" + strings.Repeat("&thing=x", 101)
	for _, path := range []string{"/managed/imports?kind=host", "/managed/imports?thing=" + id, "/managed/imports?kind=group&thing=" + id, "/managed/imports?kind=host&thing=", many} {
		if got := f.do(domain.RoleOwner, http.MethodGet, path, nil); got.status != http.StatusBadRequest {
			t.Errorf("%.60s = %d %s", path, got.status, got.raw)
		}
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

func TestImportRemoveRoute(t *testing.T) {
	t.Parallel()
	f := newAPI(t)
	request := map[string]any{"file": map[string]any{"name": "shop.yaml", "text": "name: shop\nenvs: [{name: staging}]\n"}, "validateOnly": true}
	list := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", request)
	request["validateOnly"], request["expectHash"] = false, list.body["hash"]
	if got := f.do(domain.RoleOwner, http.MethodPost, "/managed/imports", request); got.status != http.StatusCreated {
		t.Fatalf("save = %d %s", got.status, got.raw)
	}
	const path = "/managed/imports/shop/remove"
	list = f.do(domain.RoleOperator, http.MethodPost, path, map[string]any{"validateOnly": true})
	if list.status != http.StatusOK || !strings.Contains(list.raw, `"action":"goes","kind":"env","name":"staging"`) || list.body["validateOnly"] != true {
		t.Fatalf("list = %d %s", list.status, list.raw)
	}
	if got := f.do(domain.RoleOperator, http.MethodPost, path, map[string]any{}); got.status != http.StatusBadRequest {
		t.Errorf("without a list = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleOperator, http.MethodPost, path, map[string]any{"expectHash": "another"}); got.status != http.StatusConflict || got.body["code"] != "conflict" || got.body["list"] == nil {
		t.Errorf("another list = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleReader, http.MethodPost, path, map[string]any{"validateOnly": true}); got.status != http.StatusForbidden {
		t.Errorf("a reader = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleOperator, http.MethodPost, path, map[string]any{"expectHash": list.body["hash"]}); got.status != http.StatusOK || got.body["validateOnly"] != false {
		t.Errorf("removal = %d %s", got.status, got.raw)
	}
	if got := f.do(domain.RoleOwner, http.MethodPost, path, map[string]any{"validateOnly": true}); got.status != http.StatusNotFound {
		t.Errorf("a second time = %d %s", got.status, got.raw)
	}
}
