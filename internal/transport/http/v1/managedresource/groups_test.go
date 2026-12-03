package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestManagedAPIHostGroups(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path = "/managed/groups"
	body := map[string]any{"name": "web", "selector": "tier=web"}

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")
	web := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	webPath := path + "/" + web.body["id"].(string)
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate name")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "bad", "selector": "facts.nope=1"}), http.StatusBadRequest, "unknown fact")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "bad"}), http.StatusBadRequest, "empty definition")
	all := f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "all", "includes": []string{"web"}}), http.StatusCreated, "create with include")
	allPath := path + "/" + all.body["id"].(string)

	for _, ref := range []string{webPath, path + "/web"} {
		if got := f.expect(f.do(reader, http.MethodGet, ref, nil), http.StatusOK, "get "+ref); got.body["name"] != "web" {
			t.Fatalf("get = %s", got.raw)
		}
	}
	f.expect(f.do(reader, http.MethodGet, path+"/nope", nil), http.StatusNotFound, "unknown group")
	page := f.expect(f.do(reader, http.MethodGet, path+"?limit=1", nil), http.StatusOK, "first page")
	if len(items(page)) != 1 || page.body["nextCursor"] == nil {
		t.Fatalf("first page = %s", page.raw)
	}

	update := map[string]any{"expectedRevision": 1, "selector": "tier=db"}
	f.expect(f.do(reader, http.MethodPut, webPath, update), http.StatusForbidden, "reader update")
	cycle := f.expect(f.do(operator, http.MethodPut, webPath, map[string]any{"expectedRevision": 1, "includes": []string{"all"}}), http.StatusBadRequest, "cycle")
	if !strings.Contains(cycle.raw, "include itself") {
		t.Fatalf("cycle body = %s", cycle.raw)
	}
	if got := f.expect(f.do(operator, http.MethodPut, webPath, update), http.StatusOK, "update"); got.body["revision"] != float64(2) {
		t.Fatalf("update = %s", got.raw)
	}
	f.expect(f.do(operator, http.MethodPut, webPath, update), http.StatusConflict, "stale update")

	f.expect(f.do(reader, http.MethodDelete, allPath+"?revision=1", nil), http.StatusForbidden, "reader delete")
	f.expect(f.do(operator, http.MethodDelete, webPath+"?revision=2", nil), http.StatusConflict, "delete included group")
	f.expect(f.do(operator, http.MethodDelete, allPath, nil), http.StatusBadRequest, "delete without revision")
	f.expect(f.do(operator, http.MethodDelete, allPath+"?revision=9", nil), http.StatusConflict, "stale delete")
	f.expect(f.do(operator, http.MethodDelete, allPath+"?revision=1", nil), http.StatusNoContent, "delete")
	f.expect(f.do(operator, http.MethodDelete, webPath+"?revision=2", nil), http.StatusNoContent, "delete freed group")
}

func TestManagedAPIHostGroupTargets(t *testing.T) {
	f := newAPI(t)
	f.expect(f.do(domain.RoleOperator, http.MethodPost, "/managed/groups", map[string]any{"name": "web", "selector": "tier=web"}),
		http.StatusCreated, "create")

	preview := f.expect(f.do(domain.RoleReader, http.MethodPost, "/managed/operations/preview",
		map[string]any{"targets": map[string]any{"groups": []string{"web"}}}), http.StatusOK, "preview")
	if echo, _ := preview.body["groups"].([]any); len(echo) != 1 || echo[0] != "web" || len(preview.body["hosts"].([]any)) != 2 {
		t.Fatalf("preview = %s", preview.raw)
	}
	f.expect(f.do(domain.RoleReader, http.MethodPost, "/managed/operations/preview",
		map[string]any{"targets": map[string]any{"groups": []string{"nope"}}}), http.StatusBadRequest, "unknown group")
	if got := f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts?group=web&selector=name%3Dhost-1", nil),
		http.StatusOK, "list by group"); len(items(got)) != 1 {
		t.Fatalf("list = %s", got.raw)
	}
	f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/hosts?group=nope", nil), http.StatusBadRequest, "list unknown group")
}
