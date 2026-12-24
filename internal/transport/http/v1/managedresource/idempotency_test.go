package managedresource_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func (f *apiFixture) submitWithKey(role domain.Role, body any, keys ...string) response {
	f.t.Helper()
	return f.postWithKey(role, "/managed/operations", body, keys...)
}

func (f *apiFixture) postWithKey(role domain.Role, path string, body any, keys ...string) response {
	f.t.Helper()
	return f.postWithKeyAs("1", role, path, body, keys...)
}

func (f *apiFixture) postWithKeyAs(user string, role domain.Role, path string, body any, keys ...string) response {
	f.t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		f.t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("X-Role", string(role))
	request.Header.Set("X-User", user)
	for _, key := range keys {
		request.Header.Add("Idempotency-Key", key)
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	out := response{status: recorder.Code, raw: recorder.Body.String(), location: recorder.Header().Get("Location")}
	_ = json.Unmarshal(recorder.Body.Bytes(), &out.body)
	return out
}

func (f *apiFixture) operationCount() int {
	f.t.Helper()
	return len(items(f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/operations", nil), http.StatusOK, "list operations")))
}

// B8 exit (ADR-072 §1): a duplicate submit returns the same Operation.
func TestSubmitIdempotencyKey(t *testing.T) {
	f := newAPI(t)
	const operator, reader = domain.RoleOperator, domain.RoleReader
	run := map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30}
	web := map[string]any{"targets": map[string]any{"selector": "tier=web"}, "task": run, "concurrency": 1}
	ids := []string{string(f.hosts[0].Metadata.ID), string(f.hosts[1].Metadata.ID)}

	for name, keys := range map[string][]string{"empty": {""}, "space": {"a b"}, "two": {"a", "b"}, "long": {string(bytes.Repeat([]byte("k"), 129))}} {
		f.expect(f.submitWithKey(operator, web, keys...), http.StatusBadRequest, name+" key")
	}
	// A failed submit does not use the key up.
	stale := map[string]any{"targets": web["targets"], "expectTargetsHash": "stale", "task": run, "concurrency": 1}
	f.expect(f.submitWithKey(operator, stale, "deploy-1"), http.StatusConflict, "stale hash")
	first := f.expect(f.submitWithKey(operator, web, "deploy-1"), http.StatusAccepted, "first")
	if first.body["idempotencyKey"] != "deploy-1" {
		t.Fatalf("no echo: %s", first.raw)
	}

	// The same request returns it, whatever the previewed hash now says and
	// even after the rule matches other hosts.
	host := f.hosts[0]
	f.expect(f.do(operator, http.MethodPatch, "/managed/hosts/"+string(host.Metadata.ID)+"/labels",
		map[string]any{"revision": host.Metadata.Revision, "labels": map[string]string{"tier": "canary"}}), http.StatusOK, "relabel")
	again := f.expect(f.submitWithKey(operator, stale, "deploy-1"), http.StatusAccepted, "repeat")
	if again.body["id"] != first.body["id"] || f.operationCount() != 1 {
		t.Fatalf("repeat = %s, operations %d", again.raw, f.operationCount())
	}

	other := map[string]any{"targets": web["targets"], "task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"reboot"}}, "timeoutSeconds": 30}, "concurrency": 1}
	reused := f.expect(f.submitWithKey(operator, other, "deploy-1"), http.StatusConflict, "different request")
	if reused.body["code"] != "idempotency_key_reused" {
		t.Fatalf("reused = %s", reused.raw)
	}
	denied := f.expect(f.submitWithKey(reader, web, "deploy-1"), http.StatusForbidden, "reader")
	if denied.body["code"] == "idempotency_key_reused" {
		t.Fatalf("a reader learned about the key: %s", denied.raw)
	}

	// Host order does not matter; without a key every submit runs.
	byID := f.expect(f.submitWithKey(operator, map[string]any{"hostIds": ids, "task": run, "concurrency": 1}, "by-id"), http.StatusAccepted, "by id")
	reversed := f.expect(f.submitWithKey(operator, map[string]any{"hostIds": []string{ids[1], ids[0]}, "task": run, "concurrency": 1}, "by-id"), http.StatusAccepted, "reversed")
	if reversed.body["id"] != byID.body["id"] {
		t.Fatalf("reversed hosts = %s", reversed.raw)
	}
	before := f.operationCount()
	f.expect(f.submitWithKey(operator, web), http.StatusAccepted, "no key")
	plain := f.expect(f.submitWithKey(operator, web), http.StatusAccepted, "no key again")
	if f.operationCount() != before+2 || plain.body["idempotencyKey"] != nil {
		t.Fatalf("unkeyed submits: %d operations, %s", f.operationCount(), plain.raw)
	}

	// Concurrent duplicates create one Operation.
	before = f.operationCount()
	results := make([]response, 6)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = f.submitWithKey(operator, web, "burst")
		}()
	}
	wg.Wait()
	for _, got := range results {
		if got.status != http.StatusAccepted || got.body["id"] != results[0].body["id"] {
			t.Fatalf("concurrent submit = %d %s", got.status, got.raw)
		}
	}
	if f.operationCount() != before+1 {
		t.Fatalf("operations after the burst = %d, want %d", f.operationCount(), before+1)
	}
}

// ADR-072 §3: retry is bounded, attached only and echoed.
func TestSubmitRetry(t *testing.T) {
	f := newAPI(t)
	submit := func(retry map[string]any, detach bool) response {
		return f.submitWithKey(domain.RoleOperator, map[string]any{"targets": map[string]any{"selector": "tier=web"},
			"task": map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}, "detach": detach}, "timeoutSeconds": 30}, "concurrency": 1, "retry": retry})
	}
	got := f.expect(submit(map[string]any{"maxAttempts": 3, "backoffSeconds": 10}, false), http.StatusAccepted, "retry")
	if echo, _ := got.body["spec"].(map[string]any)["retry"].(map[string]any); echo["maxAttempts"] != float64(3) {
		t.Fatalf("no echo: %s", got.raw)
	}
	f.expect(submit(map[string]any{"maxAttempts": 6, "backoffSeconds": 10}, false), http.StatusBadRequest, "too many attempts")
	f.expect(submit(map[string]any{"maxAttempts": 2}, false), http.StatusBadRequest, "no backoff")
	f.expect(submit(map[string]any{"maxAttempts": 2, "backoffSeconds": 10}, true), http.StatusBadRequest, "detached")
}

// A start sent again after its answer was lost returns the first run, also when
// that run has ended and its hosts are free again.
func TestStartWorkflowRunIdempotencyKey(t *testing.T) {
	f := newAPI(t)
	const owner, operator, reader = domain.RoleOwner, domain.RoleOperator, domain.RoleReader
	document := "apiVersion: machinarchy.io/workflow/v1\nstages:\n  - steps:\n      - {id: stop, kind: run, argv: [echo, stop], timeoutSeconds: 60}\n"
	workflow := f.expect(f.do(operator, http.MethodPost, "/managed/workflows", map[string]any{"name": "maintain", "document": document}), http.StatusCreated, "create")
	f.expect(f.do(operator, http.MethodPost, "/managed/workflows", map[string]any{"name": "other", "document": document}), http.StatusCreated, "create another")
	const path = "/managed/workflows/maintain/runs"
	ids := []string{string(f.hosts[0].Metadata.ID), string(f.hosts[1].Metadata.ID)}
	start := map[string]any{"hostIds": ids, "batchSize": 1}
	abort := func(run response) {
		t.Helper()
		f.expect(f.do(operator, http.MethodPost, "/managed/workflow-runs/"+run.body["id"].(string)+"/abort", nil), http.StatusOK, "abort")
	}
	count := func() int {
		t.Helper()
		return len(items(f.expect(f.do(reader, http.MethodGet, path, nil), http.StatusOK, "history")))
	}

	first := f.expect(f.postWithKey(operator, path, start, "maintain-1"), http.StatusCreated, "start")
	if first.body["idempotencyKey"] != "maintain-1" {
		t.Fatalf("the run does not echo its key: %s", first.raw)
	}
	again := f.expect(f.postWithKey(operator, path, start, "maintain-1"), http.StatusCreated, "start again while it runs")
	if again.body["id"] != first.body["id"] {
		t.Fatalf("the same key started another run: %s", again.raw)
	}
	abort(first)
	byID := "/managed/workflows/" + workflow.body["id"].(string) + "/runs"
	again = f.expect(f.postWithKey(operator, byID, start, "maintain-1"), http.StatusCreated, "start again after it ended")
	if again.body["id"] != first.body["id"] || again.body["state"] != "aborted" || count() != 1 {
		t.Fatalf("a retry after the run ended ran it again: %s", again.raw)
	}

	// Another request under the key is refused and starts nothing.
	for name, request := range map[string]struct {
		path string
		body map[string]any
	}{
		"other hosts":      {path, map[string]any{"hostIds": ids[:1], "batchSize": 1}},
		"other host order": {path, map[string]any{"hostIds": []string{ids[1], ids[0]}, "batchSize": 1}},
		"other batch size": {path, map[string]any{"hostIds": ids, "batchSize": 2}},
		"other workflow":   {"/managed/workflows/other/runs", start},
	} {
		if got := f.expect(f.postWithKey(operator, request.path, request.body, "maintain-1"), http.StatusConflict, name); got.body["code"] != "idempotency_key_reused" {
			t.Fatalf("%s = %s", name, got.raw)
		}
	}
	// Someone who may not start runs learns nothing about a key.
	if got := f.expect(f.postWithKey(reader, path, start, "maintain-1"), http.StatusForbidden, "reader"); got.body["code"] == "idempotency_key_reused" {
		t.Fatalf("reader = %s", got.raw)
	}
	for _, key := range []string{"", "a b", "ключ", string(bytes.Repeat([]byte("k"), 129))} {
		f.expect(f.postWithKey(operator, path, start, key), http.StatusBadRequest, "bad key")
	}
	f.expect(f.postWithKey(operator, path, start, "one", "two"), http.StatusBadRequest, "two keys")
	if count() != 1 {
		t.Fatalf("a refused start ran something: %d runs", count())
	}

	// Another user's equal key is their own, and a refused start uses no key up.
	held := f.expect(f.postWithKeyAs("2", owner, path, start, "maintain-1"), http.StatusCreated, "another user")
	if held.body["id"] == first.body["id"] {
		t.Fatal("a key is shared between users")
	}
	busy := f.expect(f.postWithKey(operator, path, start, "maintain-2"), http.StatusConflict, "busy hosts")
	if busy.body["code"] != "conflict" || !strings.Contains(busy.body["error"].(string), held.body["id"].(string)) {
		t.Fatalf("the refusal does not name the unfinished run: %s", busy.raw)
	}
	abort(held)
	next := f.expect(f.postWithKey(operator, path, start, "maintain-2"), http.StatusCreated, "the key of a refused start")
	abort(next)
	// Without a key every start is a new run.
	plain := f.expect(f.postWithKey(operator, path, start), http.StatusCreated, "no key")
	if plain.body["idempotencyKey"] != nil {
		t.Fatalf("a run without a key = %s", plain.raw)
	}
}
