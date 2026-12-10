package managedresource_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestManagedAPIWorkflows(t *testing.T) {
	f := newAPI(t)
	const owner, operator, reader = domain.RoleOwner, domain.RoleOperator, domain.RoleReader
	const path, runs = "/managed/workflows", "/managed/workflow-runs"
	document := "apiVersion: machinarchy.io/workflow/v1\nstages:\n  - steps:\n      - {id: stop, kind: run, argv: [echo, argument-value], timeoutSeconds: 60}\n      - {id: confirm, kind: approval}\n"
	body := map[string]any{"name": "maintain", "document": document}

	f.expect(f.do("", http.MethodGet, path, nil), http.StatusUnauthorized, "anonymous list")
	f.expect(f.do(reader, http.MethodPost, path, body), http.StatusForbidden, "reader create")
	f.expect(f.do(operator, http.MethodPost, path, map[string]any{"name": "maintain", "document": document, "extra": 1}), http.StatusBadRequest, "unknown member")
	created := f.expect(f.do(operator, http.MethodPost, path, body), http.StatusCreated, "create")
	one := path + "/" + created.body["id"].(string)
	f.expect(f.do(operator, http.MethodPost, path, body), http.StatusConflict, "duplicate name")
	f.expect(f.do(reader, http.MethodGet, path+"/maintain", nil), http.StatusOK, "get by name")
	f.expect(f.do(reader, http.MethodGet, path+"/absent", nil), http.StatusNotFound, "unknown workflow")
	if got := f.expect(f.do(reader, http.MethodGet, path, nil), http.StatusOK, "list"); len(items(got)) != 1 {
		t.Fatalf("list = %s", got.raw)
	}
	publish := map[string]any{"expectedVersion": 1, "document": document}
	f.expect(f.do(reader, http.MethodPost, one+"/versions", publish), http.StatusForbidden, "reader publish")
	f.expect(f.do(operator, http.MethodPost, one+"/versions", publish), http.StatusCreated, "publish")
	f.expect(f.do(operator, http.MethodPost, one+"/versions", publish), http.StatusConflict, "stale publish")
	if got := f.expect(f.do(reader, http.MethodGet, one+"/versions", nil), http.StatusOK, "versions"); len(items(got)) != 2 {
		t.Fatalf("versions = %s", got.raw)
	}
	if got := f.expect(f.do(reader, http.MethodGet, one+"/versions/1", nil), http.StatusOK, "reader version"); strings.Contains(got.raw, "argument-value") {
		t.Fatalf("a reader sees arguments: %s", got.raw)
	}
	if got := f.expect(f.do(operator, http.MethodGet, one+"/versions/1", nil), http.StatusOK, "version"); !strings.Contains(got.raw, "argument-value") {
		t.Fatalf("version = %s", got.raw)
	}
	f.expect(f.do(reader, http.MethodGet, one+"/versions/9", nil), http.StatusNotFound, "unknown version")

	start := map[string]any{"hostIds": []string{string(f.hosts[0].Metadata.ID), string(f.hosts[1].Metadata.ID)}, "batchSize": 1}
	f.expect(f.do(reader, http.MethodPost, one+"/runs", start), http.StatusForbidden, "reader start")
	run := f.expect(f.do(operator, http.MethodPost, one+"/runs", start), http.StatusCreated, "start")
	for _, want := range []string{`"state":"running"`, `"workflowName":"maintain"`, `"name":"host-0"`, `"id":"confirm"`, `"batches":[`} {
		if !strings.Contains(run.raw, want) {
			t.Fatalf("run lacks %s: %s", want, run.raw)
		}
	}
	if strings.Contains(run.raw, "argument-value") || strings.Contains(run.raw, "10.0.0.1") {
		t.Fatalf("a run shows arguments or addresses: %s", run.raw)
	}
	f.expect(f.do(operator, http.MethodPost, one+"/runs", start), http.StatusConflict, "busy hosts")
	at := runs + "/" + run.body["id"].(string)
	f.expect(f.do(reader, http.MethodGet, at, nil), http.StatusOK, "get run")
	f.expect(f.do(reader, http.MethodGet, runs+"/00000000-0000-4000-8000-000000000000", nil), http.StatusNotFound, "unknown run")
	if got := f.expect(f.do(reader, http.MethodGet, one+"/runs", nil), http.StatusOK, "history"); len(items(got)) != 1 {
		t.Fatalf("history = %s", got.raw)
	}
	f.expect(f.do(reader, http.MethodPost, at+"/pause", nil), http.StatusForbidden, "reader pause")
	f.expect(f.do(operator, http.MethodPost, at+"/approve", map[string]any{}), http.StatusForbidden, "operator approve")
	f.expect(f.do(owner, http.MethodPost, at+"/approve", map[string]any{}), http.StatusConflict, "nothing to approve")
	if got := f.expect(f.do(operator, http.MethodPost, at+"/pause", nil), http.StatusOK, "pause"); got.body["state"] != "paused" {
		t.Fatalf("paused = %s", got.raw)
	}
	f.expect(f.do(operator, http.MethodPost, at+"/pause", nil), http.StatusConflict, "pause twice")
	if got := f.expect(f.do(operator, http.MethodPost, at+"/resume", map[string]any{}), http.StatusOK, "resume"); got.body["state"] != "running" {
		t.Fatalf("resumed = %s", got.raw)
	}
	if got := f.expect(f.do(operator, http.MethodPost, at+"/abort", nil), http.StatusOK, "abort"); got.body["state"] != "aborted" {
		t.Fatalf("aborted = %s", got.raw)
	}
	f.expect(f.do(operator, http.MethodPost, at+"/resume", map[string]any{}), http.StatusConflict, "resume an aborted run")
}
