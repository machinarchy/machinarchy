package commands_test

import (
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// racingHost answers like a host the server updates just before each of the
// first conflicts label writes.
func racingHost(t *testing.T, conflicts int) *apiServer {
	t.Helper()
	var mu sync.Mutex
	revision := 4
	host := func() string {
		labels := `{"tier":"web"}`
		if revision > 4 {
			labels = `{"tier":"web","added":"meanwhile"}`
		}
		return fmt.Sprintf(`{"metadata":{"id":"h1","name":"web-01","revision":%d,"labels":%s},"spec":{},"status":{}}`, revision, labels)
	}
	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[` + host() + `]}`))
		case "GET /api/v1/managed/hosts/h1":
			_, _ = w.Write([]byte(host()))
		case "PATCH /api/v1/managed/hosts/h1/labels":
			if conflicts > 0 {
				conflicts--
				revision++
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"conflict","code":"conflict"}`))
				return
			}
			_, _ = w.Write([]byte(host()))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
}

func TestHostsTagAppliesAgainWhenTheHostChanged(t *testing.T) {
	server := racingHost(t, 1)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "tag", "web-01", "canary=yes")
	body := server.body(http.MethodPatch, "/api/v1/managed/hosts/h1/labels")
	if got.code != 0 {
		t.Fatalf("tag = %+v", got)
	}
	// body is the first request; the last one carries the newer host.
	last := string(server.last(t).Body)
	if !strings.Contains(last, `"revision":5`) || !strings.Contains(last, `"added":"meanwhile"`) || !strings.Contains(last, `"canary":"yes"`) {
		t.Fatalf("first = %s, last = %s", body, last)
	}
}

func TestHostsTagGivesUpWhenTheHostKeepsChanging(t *testing.T) {
	server := racingHost(t, 100)
	got := execute(t, nil, "", "--config", writeConfig(t, server.URL, "tok"), "hosts", "tag", "web-01", "canary=yes")
	if got.code != clierr.ExitFailure || !strings.Contains(got.stderr, "the host changed") {
		t.Fatalf("tag = %+v", got)
	}
}
