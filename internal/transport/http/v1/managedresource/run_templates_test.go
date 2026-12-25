package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestManagedAPIRunTemplates(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	const path = "/managed/run-templates"
	spec := map[string]any{"description": "say a word", "program": "echo",
		"args":    []any{map[string]any{"value": "argument-value"}, map[string]any{"param": map[string]any{"name": "word", "type": "word"}}},
		"targets": map[string]any{"selector": "tier=web"}}
	body := map[string]any{"name": "greet", "spec": spec}

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "greet", "spec": spec, "extra": 1}), http.StatusBadRequest, "unknown member")
	created := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate name")
	if got := f.expect(f.do(reader, http.MethodGet, path, nil), http.StatusOK, "list"); len(items(got)) != 1 || strings.Contains(got.raw, "argument-value") {
		t.Fatalf("list = %s", got.raw)
	}
	f.expect(f.do(reader, http.MethodGet, path+"/greet", nil), http.StatusOK, "get by name")
	f.expect(f.do(reader, http.MethodGet, path+"/greet/revisions/1", nil), http.StatusForbidden, "reader revision")
	f.expect(f.do(operator, http.MethodGet, path+"/greet/revisions/9", nil), http.StatusNotFound, "unknown revision")
	publish := map[string]any{"expectedRevision": 1, "spec": spec}
	f.expect(f.do(operator, http.MethodPost, path+"/greet/revisions", publish), http.StatusCreated, "publish")
	f.expect(f.do(operator, http.MethodPost, path+"/greet/revisions", publish), http.StatusConflict, "stale publish")

	const runs = "/managed/operations"
	run := map[string]any{"template": map[string]any{"ref": "greet", "revision": 1, "values": map[string]string{"word": "world"}}}
	f.expect(f.do(reader, http.MethodPost, runs, run), http.StatusForbidden, "reader run")
	f.expect(f.do(operator, http.MethodPost, runs, map[string]any{"template": run["template"],
		"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"reboot"}}}}), http.StatusBadRequest, "template and task")
	// The default target is used when none is named.
	started := f.expect(f.do(operator, http.MethodPost, runs, run), http.StatusAccepted, "run")
	for _, want := range []string{`"template":{"id":"` + created.body["id"].(string) + `","name":"greet","revision":1}`, `"world"`, `"host-0"`, `"host-1"`} {
		if !strings.Contains(started.raw, want) {
			t.Fatalf("run lacks %s: %s", want, started.raw)
		}
	}
	if strings.Contains(started.raw, `"host-2"`) {
		t.Fatalf("run left the default target: %s", started.raw)
	}
	read := f.expect(f.do(reader, http.MethodGet, runs+"/"+started.body["id"].(string), nil), http.StatusOK, "reader operation")
	if !strings.Contains(read.raw, `"name":"greet"`) || strings.Contains(read.raw, "world") || strings.Contains(read.raw, "argument-value") {
		t.Fatalf("reader operation = %s", read.raw)
	}

	// retryOf reaches the service on the template path too: this run has not
	// finished, so it cannot be retried yet.
	retried := f.expect(f.do(operator, http.MethodPost, runs, map[string]any{"template": run["template"], "retryOf": started.body["id"]}),
		http.StatusBadRequest, "retry of an unfinished run")
	if !strings.Contains(retried.raw, "has not finished") {
		t.Fatalf("retry = %s", retried.raw)
	}
	// The list is narrowed to a run's retries: this one has none.
	none := f.expect(f.do(reader, http.MethodGet, runs+"?retryOf="+started.body["id"].(string), nil), http.StatusOK, "retries")
	if strings.Contains(none.raw, started.body["id"].(string)) {
		t.Fatalf("retries = %s", none.raw)
	}

	// A repeated submit under one key returns the first Operation.
	first := f.expect(f.submitWithKey(operator, run, "greet-1"), http.StatusAccepted, "keyed")
	again := f.expect(f.submitWithKey(operator, run, "greet-1"), http.StatusAccepted, "repeat")
	if first.body["id"] != again.body["id"] {
		t.Fatalf("repeat = %s", again.raw)
	}
	other := map[string]any{"template": map[string]any{"ref": "greet", "revision": 1, "values": map[string]string{"word": "else"}}}
	f.expect(f.submitWithKey(operator, other, "greet-1"), http.StatusConflict, "key reused with other values")

	f.expect(f.do(reader, http.MethodDelete, path+"/greet", nil), http.StatusForbidden, "reader delete")
	f.expect(f.do(operator, http.MethodDelete, path+"/greet", nil), http.StatusNoContent, "delete")
	f.expect(f.do(operator, http.MethodPost, runs, run), http.StatusNotFound, "run a deleted template")
}

func TestManagedAPIRunTemplateAllowedValues(t *testing.T) {
	f := newAPI(t)
	const operator = domain.RoleOperator
	const path, runs = "/managed/run-templates", "/managed/operations"
	body := func(param map[string]any) map[string]any {
		return map[string]any{"name": "greet", "spec": map[string]any{"program": "echo",
			"args": []any{map[string]any{"param": param}}, "targets": map[string]any{"selector": "tier=web"}}}
	}
	// A server refuses a member it does not know, also this deep. One from
	// before allowed values refuses them the same way.
	f.expect(f.do(operator, http.MethodPost, path, body(map[string]any{"name": "word", "type": "word", "later": []string{"a"}})), http.StatusBadRequest, "unknown member")
	f.expect(f.do(operator, http.MethodPost, path, body(map[string]any{"name": "word", "type": "int", "allowed": []string{"a"}})), http.StatusBadRequest, "value not of the type")
	f.expect(f.do(operator, http.MethodPost, path, body(map[string]any{"name": "word", "type": "word", "allowed": []string{}})), http.StatusBadRequest, "empty list")
	f.expect(f.do(operator, http.MethodPost, path, body(map[string]any{"name": "word", "type": "word", "allowed": []string{"red", "green"}})), http.StatusCreated, "create")
	read := f.expect(f.do(operator, http.MethodGet, path+"/greet/revisions/1", nil), http.StatusOK, "read")
	if !strings.Contains(read.raw, `"allowed":["red","green"]`) {
		t.Fatalf("revision = %s", read.raw)
	}
	run := func(value string) map[string]any {
		return map[string]any{"template": map[string]any{"ref": "greet", "values": map[string]string{"word": value}}}
	}
	refused := f.expect(f.do(operator, http.MethodPost, runs, run("blue")), http.StatusBadRequest, "another value")
	if !strings.Contains(refused.raw, "word") || strings.Contains(refused.raw, "blue") {
		t.Fatalf("refusal = %s", refused.raw)
	}
	f.expect(f.do(operator, http.MethodPost, runs, run("green")), http.StatusAccepted, "a value of the list")
}
