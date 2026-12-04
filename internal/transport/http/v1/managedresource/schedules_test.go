package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestManagedAPISchedules(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path = "/managed/schedules"
	definition := func() map[string]any {
		return map[string]any{"timetable": map[string]any{"cron": "0 3 * * *", "timeZone": "Europe/Berlin"},
			"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"echo", "secret-argument"}}, "timeoutSeconds": 30}, "concurrency": 1,
			"targets": map[string]any{"selector": "tier=web"}, "maxTargets": 2}
	}
	body := definition()
	body["name"] = "nightly"

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")
	created := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	if created.body["enabled"] != true || created.body["status"].(map[string]any)["nextFireAt"] == nil {
		t.Fatalf("create = %s", created.raw)
	}
	one := path + "/" + created.body["id"].(string)
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate name")
	narrow := definition()
	narrow["name"], narrow["maxTargets"] = "narrow", 1
	f.expect(f.do(operator, http.MethodPost, path, narrow), http.StatusBadRequest, "over maxTargets")
	hashed := definition()
	hashed["name"], hashed["expectTargetsHash"] = "hashed", "stale"
	f.expect(f.do(operator, http.MethodPost, path, hashed), http.StatusConflict, "changed targets")
	// The former shape and unknown members are refused, never half-accepted.
	for _, member := range []string{"run", "capability"} {
		stale := definition()
		stale["name"], stale[member] = "stale-"+member, map[string]any{"argv": []string{"uptime"}}
		f.expect(f.do(operator, http.MethodPost, path, stale), http.StatusBadRequest, "create with "+member)
	}

	for _, ref := range []string{one, path + "/nightly"} {
		got := f.expect(f.do(reader, http.MethodGet, ref, nil), http.StatusOK, "get "+ref)
		if strings.Contains(got.raw, "secret-argument") {
			t.Fatalf("a reader sees arguments: %s", got.raw)
		}
	}
	if got := f.expect(f.do(reader, http.MethodGet, path, nil), http.StatusOK, "list"); len(items(got)) != 1 || strings.Contains(got.raw, "secret-argument") {
		t.Fatalf("list = %s", got.raw)
	}
	f.expect(f.do(reader, http.MethodGet, path+"/nope", nil), http.StatusNotFound, "unknown schedule")

	update := definition()
	update["expectedRevision"] = 1
	f.expect(f.do(reader, http.MethodPut, one, update), http.StatusForbidden, "reader update")
	update["run"] = map[string]any{"argv": []string{"uptime"}}
	f.expect(f.do(operator, http.MethodPut, one, update), http.StatusBadRequest, "update with run")
	delete(update, "run")
	f.expect(f.do(operator, http.MethodPut, one, update), http.StatusOK, "update")
	f.expect(f.do(operator, http.MethodPut, one, update), http.StatusConflict, "stale update")
	f.expect(f.do(reader, http.MethodPost, one+"/disable", map[string]any{"expectedRevision": 2}), http.StatusForbidden, "reader disable")
	off := f.expect(f.do(operator, http.MethodPost, one+"/disable", map[string]any{"expectedRevision": 2}), http.StatusOK, "disable")
	if off.body["enabled"] != false || off.body["status"].(map[string]any)["nextFireAt"] != nil {
		t.Fatalf("disable = %s", off.raw)
	}
	f.expect(f.do(reader, http.MethodPost, one+"/enable", map[string]any{"expectedRevision": 3}), http.StatusForbidden, "reader enable")
	f.expect(f.do(operator, http.MethodPost, one+"/enable", map[string]any{"expectedRevision": 3}), http.StatusOK, "enable")

	f.expect(f.do(reader, http.MethodDelete, one+"?revision=4", nil), http.StatusForbidden, "reader delete")
	f.expect(f.do(operator, http.MethodDelete, one, nil), http.StatusBadRequest, "delete without revision")
	f.expect(f.do(operator, http.MethodDelete, one+"?revision=1", nil), http.StatusConflict, "stale delete")
	f.expect(f.do(operator, http.MethodDelete, one+"?revision=4", nil), http.StatusNoContent, "delete")
	f.expect(f.do(operator, http.MethodGet, one, nil), http.StatusNotFound, "deleted")
}
