package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestManagedAPIHostRelationships(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path = "/managed/host-relationships"
	web, db := string(f.hosts[0].Metadata.ID), string(f.hosts[2].Metadata.ID)
	body := map[string]any{
		"from": map[string]any{"host": "host-0", "service": "shop.service"},
		"to":   map[string]any{"host": db},
	}

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do("nobody", http.MethodGet, path, nil), http.StatusForbidden, "list without inventory:read")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")

	created := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	from, _ := created.body["from"].(map[string]any)
	if from["hostId"] != web || from["service"] != "shop.service" {
		t.Fatalf("create = %s", created.raw)
	}
	one := path + "/" + created.body["id"].(string)
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate pair")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"from": map[string]any{"host": "host-0"}, "to": map[string]any{"host": "nope"}}),
		http.StatusNotFound, "unknown host")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"from": map[string]any{"host": "host-0"}}),
		http.StatusBadRequest, "missing end")
	same := f.expect(f.do(operator, http.MethodPost, path, map[string]any{"from": map[string]any{"host": "host-0"}, "to": map[string]any{"host": web}}),
		http.StatusBadRequest, "equal ends")
	if !strings.Contains(same.raw, "must differ") {
		t.Fatalf("equal ends = %s", same.raw)
	}

	for query, want := range map[string]int{"": 1, "?host=host-0": 1, "?host=" + db: 1, "?host=host-1": 0} {
		if got := f.expect(f.do(reader, http.MethodGet, path+query, nil), http.StatusOK, "list "+query); len(items(got)) != want {
			t.Fatalf("list %q = %s", query, got.raw)
		}
	}
	f.expect(f.do(reader, http.MethodGet, path+"?host=nope", nil), http.StatusNotFound, "list unknown host")

	f.expect(f.do(reader, http.MethodDelete, one, nil), http.StatusForbidden, "reader delete")
	f.expect(f.do(operator, http.MethodDelete, one, nil), http.StatusNoContent, "delete")
	f.expect(f.do(operator, http.MethodDelete, one, nil), http.StatusNotFound, "delete again")
}
