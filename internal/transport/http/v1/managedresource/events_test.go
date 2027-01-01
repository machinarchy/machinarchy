package managedresource_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

// stream reads an event stream until its request deadline ends it.
func (f *apiFixture) stream(role domain.Role, path, lastEventID string, deadline time.Duration) *httptest.ResponseRecorder {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), deadline)
	defer cancel()
	request := httptest.NewRequest(http.MethodGet, path, nil).WithContext(ctx)
	if role != "" {
		request.Header.Set("X-Role", string(role))
	}
	if lastEventID != "" {
		request.Header.Set("Last-Event-ID", lastEventID)
	}
	recorder := httptest.NewRecorder()
	f.server.ServeHTTP(recorder, request)
	return recorder
}

// lastID returns the last event id of a stream.
func lastID(body string) string {
	id := ""
	for _, line := range strings.Split(body, "\n") {
		if value, ok := strings.CutPrefix(line, "id: "); ok {
			id = value
		}
	}
	return id
}

func TestHostEventsSayWhenHostsChanged(t *testing.T) {
	f := newAPI(t)
	f.expect(f.do("", http.MethodGet, "/managed/hosts/events", nil), http.StatusUnauthorized, "anonymous stream")

	first := f.stream(domain.RoleReader, "/managed/hosts/events", "", 1500*time.Millisecond)
	if first.Code != http.StatusOK || first.Header().Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream = %d %q", first.Code, first.Header())
	}
	id := lastID(first.Body.String())
	if id == "" || !strings.Contains(first.Body.String(), "event: hosts\ndata: {}\n\n") {
		t.Fatalf("first stream = %q", first.Body)
	}

	// A reconnect that already knows this state hears nothing.
	again := f.stream(domain.RoleReader, "/managed/hosts/events", id, 1500*time.Millisecond)
	if strings.Contains(again.Body.String(), "event:") {
		t.Fatalf("unchanged hosts were reported: %q", again.Body)
	}

	f.expect(f.do(domain.RoleOwner, http.MethodPatch, "/managed/hosts/"+string(f.hosts[0].Metadata.ID)+"/labels",
		map[string]any{"revision": f.hosts[0].Metadata.Revision, "labels": map[string]string{"zone": "a"}}), http.StatusOK, "label a host")
	changed := f.stream(domain.RoleReader, "/managed/hosts/events", id, 1500*time.Millisecond)
	if next := lastID(changed.Body.String()); next == "" || next == id {
		t.Fatalf("a changed host was not reported: %q", changed.Body)
	}
}

func TestOperationEventsFollowARunAndKeepItsInputFromReaders(t *testing.T) {
	f := newAPI(t)
	submitted := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/operations", map[string]any{
		"hostIds":     []any{f.hosts[0].Metadata.ID},
		"task":        map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30},
		"concurrency": 1,
	}), http.StatusAccepted, "submit")
	id, _ := submitted.body["id"].(string)
	path := "/managed/operations/" + id + "/events"

	// No worker runs here, so the operation stays queued and not "done".
	open := f.stream(domain.RoleReader, path, "", 1500*time.Millisecond)
	if open.Code != http.StatusOK || !strings.Contains(open.Body.String(), "event: operation\ndata: {") {
		t.Fatalf("stream = %d %q", open.Code, open.Body)
	}
	if strings.Contains(open.Body.String(), "event: done") || strings.Contains(open.Body.String(), "uptime") {
		t.Fatalf("a reader's queued stream = %q", open.Body)
	}

	f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/operations/"+id+"/cancel", nil), http.StatusAccepted, "cancel")
	ended := f.stream(domain.RoleOwner, path, "", 10*time.Second)
	if !strings.Contains(ended.Body.String(), "event: done\n") {
		t.Fatalf("a finished stream = %q", ended.Body)
	}

	f.expect(f.do(domain.RoleReader, http.MethodGet, "/managed/operations/00000000-0000-4000-8000-000000000000/events", nil),
		http.StatusNotFound, "unknown operation")
}

// storeOutput gives the run's one target output, as the worker would.
func (f *apiFixture) storeOutput(id, stdout string) {
	f.t.Helper()
	ctx := context.Background()
	operation, err := f.stores.Operations.GetOperation(ctx, 1, resource.ID(id))
	if err != nil {
		f.t.Fatal(err)
	}
	expected := operation.Revision
	operation.Revision++
	operation.Status.State = resource.OperationRunning
	started := time.Now().UTC()
	operation.StartedAt = &started
	if err := f.stores.Operations.UpdateOperation(ctx, operation, expected); err != nil {
		f.t.Fatal(err)
	}
	exit := 0
	if err := f.stores.Operations.UpdateOperationTarget(ctx, resource.UpdateOperationTargetCommand{WorkspaceID: 1,
		OperationID: operation.ID, HostID: f.hosts[0].Metadata.ID, State: resource.TargetSucceeded,
		Result: &resource.TargetResult{ExitCode: &exit, Stdout: stdout}}); err != nil {
		f.t.Fatal(err)
	}
}

func TestOperationEventsSendStoredOutputOnlyToThoseWhoMayRun(t *testing.T) {
	f := newAPI(t)
	submitted := f.expect(f.do(domain.RoleOwner, http.MethodPost, "/managed/operations", map[string]any{
		"hostIds":     []any{f.hosts[0].Metadata.ID},
		"task":        map[string]any{"name": "exec.run", "input": map[string]any{"argv": []string{"uptime"}}, "timeoutSeconds": 30},
		"concurrency": 1,
	}), http.StatusAccepted, "submit")
	id, _ := submitted.body["id"].(string)
	f.storeOutput(id, "secret-output")

	for role, sees := range map[domain.Role]bool{domain.RoleReader: false, domain.RoleOperator: true, domain.RoleOwner: true} {
		body := f.stream(role, "/managed/operations/"+id+"/events", "", 1500*time.Millisecond).Body.String()
		if !strings.Contains(body, "event: operation\n") {
			t.Fatalf("%s: no operation event: %q", role, body)
		}
		if got := strings.Contains(body, "event: output\n"); got != sees {
			t.Errorf("%s: output event = %v, want %v", role, got, sees)
		}
		// Who may not see it is told so, before anything else.
		if want := fmt.Sprintf("event: access\ndata: {\"output\":%t}\n\nevent: operation\n", sees); !strings.Contains(body, want) {
			t.Errorf("%s: the stream does not say whether it shows the output: %q", role, body)
		}
		// Neither event may carry it to a reader.
		if got := strings.Contains(body, "secret-output"); got != sees {
			t.Errorf("%s: sees the output = %v, want %v", role, got, sees)
		}
	}
}

// streamLifetime in events.go is 20 s, so a stream that ends sooner ended for
// the reason under test.
func TestEventStreamsEndAheadOfTheRequestDeadline(t *testing.T) {
	f := newAPI(t)
	const deadline = 3 * time.Second
	started := time.Now()
	stream := f.stream(domain.RoleReader, "/managed/hosts/events", "", deadline)
	if stream.Code != http.StatusOK {
		t.Fatalf("stream = %d %q", stream.Code, stream.Body)
	}
	// One second is left of the deadline to write the last events.
	if took := time.Since(started); took >= deadline-500*time.Millisecond {
		t.Fatalf("the stream took %s of a %s deadline", took, deadline)
	}
}

func TestEventStreamsEndWhenTheServerStops(t *testing.T) {
	f := newAPI(t)
	stopping := make(chan struct{})
	f.handler.SetStopping(stopping)
	time.AfterFunc(200*time.Millisecond, func() { close(stopping) })
	started := time.Now()
	stream := f.stream(domain.RoleReader, "/managed/hosts/events", "", 30*time.Second)
	if stream.Code != http.StatusOK {
		t.Fatalf("stream = %d %q", stream.Code, stream.Body)
	}
	if took := time.Since(started); took >= 10*time.Second {
		t.Fatalf("a stopping server left the stream open for %s", took)
	}
}
