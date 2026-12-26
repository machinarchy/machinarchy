package managedresource_test

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// A document that names files is stored as one with the texts in place, by all
// three routes, and every mistake is said at once (ADR-132 §1).
func TestManagedAPIConfigurationWithFiles(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path = "/managed/configurations"
	head := "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: conf\n    type: file\n    spec: {path: /etc/motd, "
	const text = "a: \"b\"\n\ttab # no comment\n"
	inPlace, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	named := head + "contentFile: conf/motd}\n"
	files := []map[string]any{{"name": "conf/motd", "text": text}}
	body := func(document string, more map[string]any) map[string]any {
		out := map[string]any{"document": document}
		maps.Copy(out, more)
		return out
	}

	want := f.expect(f.do(operator, http.MethodPost, path+"/validate", body(head+"content: "+string(inPlace)+"}\n", nil)), http.StatusOK, "in place").body["sha256"]
	if got := f.expect(f.do(operator, http.MethodPost, path+"/validate", body(named, map[string]any{"file": "motd.yaml", "files": files})), http.StatusOK, "validate"); got.body["sha256"] != want {
		t.Fatalf("validate = %s, want %v", got.raw, want)
	}
	f.expect(f.do(reader, http.MethodPost, path+"/validate", body(named, map[string]any{"files": files})), http.StatusForbidden, "reader")
	created := f.expect(f.do(operator, http.MethodPost, path, body(named, map[string]any{"name": "motd", "files": files})), http.StatusCreated, "create")
	revisions := path + "/" + created.body["id"].(string) + "/revisions"
	if got := f.expect(f.do(operator, http.MethodPost, revisions, body(named, map[string]any{"expectedRevision": 1, "files": files, "ifChanged": true})), http.StatusOK, "the same again"); got.body["sha256"] != want {
		t.Fatalf("publish = %s, want %v", got.raw, want)
	}

	for name, c := range map[string]struct {
		document string
		files    []map[string]any
		want     []string
	}{
		"a private key":     {named, []map[string]any{{"name": "conf/motd", "text": "-----BEGIN PRIVATE KEY-----\n"}}, []string{`"line":5`, "private key"}},
		"outside":           {head + "contentFile: ../motd}\n", files, []string{"motd.yaml", "in the folder of"}},
		"nothing names it":  {named, append(files[:1:1], map[string]any{"name": "other", "text": "x"}), []string{`"file":"other"`, "nothing in the configuration names it"}},
		"both texts":        {head + "contentFile: conf/motd, content: x}\n", files, []string{"only one of"}},
		"two at once":       {named + "  - {id: b, type: file, spec: {path: relative, content: x}}\n", []map[string]any{{"name": "x", "text": "x"}}, []string{"conf/motd", "whole path from the root"}},
		"a file sent twice": {named, append(files[:1:1], files[0]), []string{"twice"}},
	} {
		t.Run(name, func(t *testing.T) {
			for route, more := range map[string]map[string]any{path: {"name": "x"}, path + "/validate": {}, revisions: {"expectedRevision": 1}} {
				more["file"], more["files"] = "motd.yaml", c.files
				got := f.expect(f.do(operator, http.MethodPost, route, body(c.document, more)), http.StatusBadRequest, route)
				for _, want := range append(c.want, `"mistakes":[`, `"code":"invalid_request"`) {
					if !strings.Contains(got.raw, want) {
						t.Errorf("%s = %s, want %q", route, got.raw, want)
					}
				}
			}
		})
	}
}

func TestManagedAPIConfigurations(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path, assignments = "/managed/configurations", "/managed/config-assignments"
	document := "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec: {path: /etc/motd, content: hello}\n"
	body := map[string]any{"name": "motd", "document": document}

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")
	bad := f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "bad",
		"document": "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: a\n    type: file\n    spec: {path: relative-secret-value, content: x}\n"}), http.StatusBadRequest, "bad path")
	if strings.Contains(bad.raw, "relative-secret-value") {
		t.Fatalf("an error echoes a value: %s", bad.raw)
	}
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "motd", "document": document, "extra": 1}), http.StatusBadRequest, "unknown member")
	created := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	one := path + "/" + created.body["id"].(string)
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate name")
	f.expect(f.do(reader, http.MethodGet, path+"/motd", nil), http.StatusOK, "get by name")
	if got := f.expect(f.do(reader, http.MethodGet, path, nil), http.StatusOK, "list"); len(items(got)) != 1 {
		t.Fatalf("list = %s", got.raw)
	}
	publish := map[string]any{"expectedRevision": 1, "document": document}
	f.expect(f.do(reader, http.MethodPost, one+"/revisions", publish), http.StatusForbidden, "reader publish")
	f.expect(f.do(operator, http.MethodPost, one+"/revisions", publish), http.StatusCreated, "publish")
	f.expect(f.do(operator, http.MethodPost, one+"/revisions", publish), http.StatusConflict, "stale publish")
	if got := f.expect(f.do(reader, http.MethodGet, one+"/revisions?cursor=1", nil), http.StatusOK, "revisions"); len(items(got)) != 1 || strings.Contains(got.raw, "/etc/motd") {
		t.Fatalf("revisions = %s", got.raw)
	}
	if got := f.expect(f.do(operator, http.MethodGet, path+"/motd/revisions/2", nil), http.StatusOK, "revision"); got.body["document"] == nil || got.body["textHidden"] != nil || got.body["sha256"] == "" {
		t.Fatalf("revision = %s", got.raw)
	}
	if got := f.expect(f.do(reader, http.MethodGet, path+"/motd/revisions/2", nil), http.StatusOK, "revision of a reader"); got.body["document"] != nil ||
		got.body["textHidden"] != true || strings.Contains(got.raw, "hello") || !strings.Contains(got.raw, `"target":"/etc/motd"`) {
		t.Fatalf("a reader gets %s", got.raw)
	}
	f.expect(f.do(reader, http.MethodGet, one+"/revisions/3", nil), http.StatusNotFound, "unknown revision")
	f.expect(f.do(reader, http.MethodGet, one+"/revisions/x", nil), http.StatusBadRequest, "bad revision number")
	digest := "sha256:" + f.expect(f.do(reader, http.MethodGet, one+"/revisions/1", nil), http.StatusOK, "revision 1").body["sha256"].(string)
	if got := f.expect(f.do(reader, http.MethodGet, one+"/revisions/"+digest, nil), http.StatusOK, "revision by digest"); got.body["number"] != float64(2) {
		t.Fatalf("by digest = %s", got.raw)
	}
	unknownDigest := "sha256:" + strings.Repeat("0", 64)
	f.expect(f.do(reader, http.MethodGet, one+"/revisions/"+unknownDigest, nil), http.StatusNotFound, "unknown digest")
	f.expect(f.do(reader, http.MethodGet, one+"/revisions/"+digest[:20], nil), http.StatusBadRequest, "shortened digest")
	f.expect(f.do("", http.MethodGet, one+"/revisions/"+digest, nil), http.StatusUnauthorized, "anonymous by digest")
	source := map[string]any{"repository": "https://git.example/ops.git", "commit": strings.Repeat("a", 40), "path": "motd.yaml"}
	unchanged := map[string]any{"expectedRevision": 2, "document": document, "source": source, "ifChanged": true}
	if got := f.expect(f.do(operator, http.MethodPost, one+"/revisions", unchanged), http.StatusOK, "unchanged publish"); got.body["number"] != float64(2) {
		t.Fatalf("unchanged publish = %s", got.raw)
	}
	f.expect(f.do(operator, http.MethodPost, one+"/revisions", map[string]any{"expectedRevision": 2, "document": document,
		"source": map[string]any{"commit": "main"}}), http.StatusBadRequest, "bad source")
	sourced := f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "sourced", "document": document, "source": source}), http.StatusCreated, "create with a source")
	if got := f.expect(f.do(reader, http.MethodGet, path+"/"+sourced.body["id"].(string)+"/revisions/1", nil), http.StatusOK, "sourced revision"); !strings.Contains(got.raw, strings.Repeat("a", 40)) {
		t.Fatalf("sourced revision = %s", got.raw)
	}
	f.expect(f.do(operator, http.MethodDelete, path+"/"+sourced.body["id"].(string)+"?revision=1", nil), http.StatusNoContent, "delete sourced")

	assignment := map[string]any{"name": "web", "configurationId": created.body["id"], "revision": 2,
		"targets": map[string]any{"selector": "tier=web"}, "maxTargets": 2}
	f.expect(f.do(reader, http.MethodPost, assignments, assignment), http.StatusForbidden, "reader assign")
	assignment["mode"] = "apply"
	f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusBadRequest, "unknown mode")
	delete(assignment, "mode")
	assignment["revision"] = uint64(1) << 63
	f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusBadRequest, "revision out of range")
	assignment["revision"] = digest[:20]
	f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusBadRequest, "assign a shortened digest")
	assignment["revision"] = unknownDigest
	f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusNotFound, "assign an unknown digest")
	assignment["revision"] = digest
	f.expect(f.do(reader, http.MethodPost, assignments, assignment), http.StatusForbidden, "reader assigns by digest")
	assigned := f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusCreated, "assign by digest")
	if assigned.body["mode"] != "detect" || assigned.body["revision"] != float64(2) {
		t.Fatalf("assignment = %s", assigned.raw)
	}
	two := assignments + "/" + assigned.body["id"].(string)
	f.expect(f.do(reader, http.MethodGet, assignments+"/web", nil), http.StatusOK, "get assignment")
	if got := f.expect(f.do(reader, http.MethodGet, assignments, nil), http.StatusOK, "list assignments"); len(items(got)) != 1 {
		t.Fatalf("assignments = %s", got.raw)
	}
	explain := assignments + "/web/items/motd/explain"
	if got := f.expect(f.do(reader, http.MethodGet, explain, nil), http.StatusOK, "explain item"); got.body["itemId"] != "motd" {
		t.Fatalf("explain = %s", got.raw)
	}
	f.expect(f.do("", http.MethodGet, explain, nil), http.StatusUnauthorized, "anonymous explain")
	f.expect(f.do(reader, http.MethodGet, assignments+"/web/items/none/explain", nil), http.StatusNotFound, "explain an unknown item")
	f.expect(f.do(reader, http.MethodGet, assignments+"/missing/items/motd/explain", nil), http.StatusNotFound, "explain an unknown assignment")
	f.expect(f.do(reader, http.MethodGet, "/managed/hosts/00000000-0000-4000-8000-000000000000/explain", nil), http.StatusNotFound, "explain an unknown host")
	f.expect(f.do(reader, http.MethodGet, "/managed/hosts/x/explain", nil), http.StatusBadRequest, "explain a bad host ID")
	for _, base := range []string{"/managed/config-plans/", "/managed/operations/"} {
		unknown := base + "00000000-0000-4000-8000-000000000000/provenance"
		f.expect(f.do(reader, http.MethodGet, unknown, nil), http.StatusNotFound, "trace something unknown")
		f.expect(f.do("", http.MethodGet, unknown, nil), http.StatusUnauthorized, "anonymous trace")
		f.expect(f.do(reader, http.MethodGet, base+"x/provenance", nil), http.StatusBadRequest, "trace a bad ID")
	}
	// Promotion and rollback each move an assignment and answer with its plan.
	assignment["name"], assignment["revision"] = "next", 2
	next := assignments + "/" + f.expect(f.do(operator, http.MethodPost, assignments, assignment), http.StatusCreated, "assign next").body["id"].(string)
	rollback := map[string]any{"expectedResourceVersion": 1, "to": 1}
	f.expect(f.do("", http.MethodPost, next+"/rollback", rollback), http.StatusUnauthorized, "anonymous rollback")
	f.expect(f.do(reader, http.MethodPost, next+"/rollback", rollback), http.StatusForbidden, "reader rolls back")
	f.expect(f.do(operator, http.MethodPost, next+"/rollback", map[string]any{"expectedResourceVersion": 1, "to": digest[:20]}), http.StatusBadRequest, "roll back to a shortened digest")
	f.expect(f.do(operator, http.MethodPost, next+"/rollback", map[string]any{"expectedResourceVersion": 1}), http.StatusBadRequest, "roll back to nothing")
	rolled := f.expect(f.do(operator, http.MethodPost, next+"/rollback", rollback), http.StatusOK, "rollback")
	if moved := rolled.body["assignment"].(map[string]any); moved["revision"] != float64(1) || (rolled.body["plan"] == nil) == (rolled.body["planError"] == nil) {
		t.Fatalf("rollback = %s", rolled.raw)
	}
	f.expect(f.do(operator, http.MethodPost, next+"/rollback", rollback), http.StatusConflict, "stale rollback")
	f.expect(f.do(reader, http.MethodPost, next+"/promote", map[string]any{"expectedResourceVersion": 2, "from": "web"}), http.StatusForbidden, "reader promotes")
	f.expect(f.do(operator, http.MethodPost, next+"/promote", map[string]any{"expectedResourceVersion": 2}), http.StatusBadRequest, "promote from nothing")
	f.expect(f.do(operator, http.MethodPost, next+"/promote", map[string]any{"expectedResourceVersion": 2, "from": "missing"}), http.StatusNotFound, "promote from an unknown assignment")
	delete(assignment, "name")
	assignment["revision"], assignment["expectedResourceVersion"] = digest, 1
	f.expect(f.do(operator, http.MethodPut, two, assignment), http.StatusOK, "update")
	f.expect(f.do(operator, http.MethodPut, two, assignment), http.StatusConflict, "stale update")
	// Standing approval of enforcement is an owner's decision, and a detect assignment has none to give.
	approval := map[string]any{"expectedResourceVersion": 2}
	f.expect(f.do(reader, http.MethodPost, two+"/approval", approval), http.StatusForbidden, "reader approves enforcement")
	f.expect(f.do(operator, http.MethodPost, two+"/approval", approval), http.StatusForbidden, "operator approves enforcement")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, two+"/approval", map[string]any{"expectedResourceVersion": 2, "extra": 1}), http.StatusBadRequest, "unknown member")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, two+"/approval", map[string]any{"expectedResourceVersion": 1}), http.StatusConflict, "stale approval")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, two+"/approval", approval), http.StatusBadRequest, "approving a detect assignment")
	f.expect(f.do(domain.RoleOwner, http.MethodPost, assignments+"/missing/approval", approval), http.StatusNotFound, "approving an unknown assignment")
	// Maintenance windows and suppressions: anyone who may edit an assignment sets them, readers only list.
	pauses := two + "/pauses"
	until := time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	suppress := map[string]any{"kind": "suppression", "endsAt": until, "reason": "investigating"}
	f.expect(f.do(reader, http.MethodPost, pauses, suppress), http.StatusForbidden, "reader pauses")
	f.expect(f.do(operator, http.MethodPost, pauses, map[string]any{"kind": "suppression", "endsAt": until, "reason": "x", "extra": 1}), http.StatusBadRequest, "unknown member")
	f.expect(f.do(operator, http.MethodPost, pauses, map[string]any{"kind": "suppression", "endsAt": until, "reason": ""}), http.StatusBadRequest, "pause without a reason")
	f.expect(f.do(operator, http.MethodPost, pauses, map[string]any{"kind": "window", "startsAt": until, "endsAt": until, "reason": "empty"}), http.StatusBadRequest, "empty window")
	f.expect(f.do(operator, http.MethodPost, assignments+"/missing/pauses", suppress), http.StatusNotFound, "pausing an unknown assignment")
	paused := f.expect(f.do(operator, http.MethodPost, pauses, suppress), http.StatusCreated, "pause")
	if paused.body["kind"] != "suppression" || paused.body["reason"] != "investigating" {
		t.Fatalf("pause = %s", paused.raw)
	}
	if got := f.expect(f.do(reader, http.MethodGet, pauses, nil), http.StatusOK, "list pauses"); !strings.Contains(got.raw, paused.body["id"].(string)) {
		t.Fatalf("pauses = %s", got.raw)
	}
	pauseID := pauses + "/" + paused.body["id"].(string)
	f.expect(f.do(reader, http.MethodDelete, pauseID, nil), http.StatusForbidden, "reader resumes")
	f.expect(f.do(operator, http.MethodDelete, pauses+"/x", nil), http.StatusBadRequest, "resume with a bad ID")
	f.expect(f.do(operator, http.MethodDelete, pauseID, nil), http.StatusNoContent, "resume")
	f.expect(f.do(operator, http.MethodDelete, pauseID, nil), http.StatusNotFound, "resume twice")
	f.expect(f.do(operator, http.MethodDelete, one+"?revision=2", nil), http.StatusConflict, "configuration in use")
	f.expect(f.do(reader, http.MethodDelete, two+"?resourceVersion=2", nil), http.StatusForbidden, "reader delete assignment")
	f.expect(f.do(operator, http.MethodDelete, two, nil), http.StatusBadRequest, "delete without a version")
	f.expect(f.do(operator, http.MethodDelete, two+"?resourceVersion=2", nil), http.StatusNoContent, "delete assignment")
	f.expect(f.do(operator, http.MethodDelete, next+"?resourceVersion=2", nil), http.StatusNoContent, "delete next")
	f.expect(f.do(operator, http.MethodDelete, one+"?revision=2", nil), http.StatusNoContent, "delete")
	f.expect(f.do(reader, http.MethodGet, one, nil), http.StatusNotFound, "deleted")
}

func TestManagedAPIValidate(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	document := "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: motd\n    type: file\n    spec: {path: /etc/motd, content: hello}\n"
	for path, tc := range map[string]struct{ good, bad map[string]any }{
		"/managed/configurations": {map[string]any{"document": document}, map[string]any{"document": strings.Replace(document, "/etc/motd", "secret-value", 1)}},
		"/managed/run-templates":  {map[string]any{"spec": map[string]any{"program": "uptime"}}, map[string]any{"spec": map[string]any{"program": "uptime", "timeoutSeconds": -1}}},
	} {
		check := path + "/validate"
		f.expect(f.do("", http.MethodPost, check, tc.good), http.StatusUnauthorized, "anonymous")
		f.expect(f.do(reader, http.MethodPost, check, tc.good), http.StatusForbidden, "reader")
		f.expect(f.do(operator, http.MethodPost, check, tc.good), http.StatusOK, "valid")
		refused := f.expect(f.do(operator, http.MethodPost, check, tc.bad), http.StatusBadRequest, "not valid")
		if strings.Contains(refused.raw, "secret-value") {
			t.Fatalf("a refusal echoes a value: %s", refused.raw)
		}
		tc.bad["name"] = "same"
		if created := f.expect(f.do(operator, http.MethodPost, path, tc.bad), http.StatusBadRequest, "create"); created.body["error"] != refused.body["error"] {
			t.Errorf("%s: check says %s, create %s", path, refused.raw, created.raw)
		}
		f.expect(f.do(operator, http.MethodPost, check, map[string]any{"extra": 1}), http.StatusBadRequest, "unknown member")
		if list := f.expect(f.do(operator, http.MethodGet, path, nil), http.StatusOK, "list"); len(items(list)) != 0 {
			t.Fatalf("%s: the check stored something: %s", path, list.raw)
		}
		// The word is also a name somebody may have given.
		tc.good["name"] = "validate"
		f.expect(f.do(operator, http.MethodPost, path, tc.good), http.StatusCreated, "create one named validate")
		if got := f.expect(f.do(reader, http.MethodGet, check, nil), http.StatusOK, "read it"); got.body["name"] != "validate" {
			t.Fatalf("read by name = %s", got.raw)
		}
	}
}
