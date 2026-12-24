package commands_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

const webRunID = "22222222-2222-7222-8222-222222222222"

// webServer answers one finished run, one held run and the version document.
func webServer(t *testing.T, ui, state string) *apiServer {
	t.Helper()
	routes := map[string]string{
		"/api/v1/version": `{"version":"1.0.0"` + ui + `}`,
		"/api/v1/managed/operations/" + webRunID: `{"id":"` + webRunID + `","createdAt":"2026-12-01T00:00:00Z",` +
			`"spec":{"task":{"name":"exec.run","input":{"argv":["uptime"]},"timeoutSeconds":60}},` +
			`"status":{"state":"` + state + `","targets":[{"spec":{"hostId":"1","displayName":"web-01"},"state":"Succeeded"}]}}`,
	}

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, ok := routes[r.URL.Path]
		if !ok {
			w.WriteHeader(http.StatusNotFound)

			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
}

func TestRunShowsItsWebAddress(t *testing.T) {
	for _, state := range []string{"Succeeded", "PendingApproval"} {
		server := webServer(t, `,"ui":true`, state)
		got := runHome(t, sessionConfig(t, server.URL, inHours(1)), nil, "run", webRunID)
		if want := "Web:  " + server.URL + "/runs/" + webRunID; !strings.Contains(got.stderr, want) || strings.Contains(got.stdout, want) {
			t.Errorf("%s: want %q on stderr, got %+v", state, want, got)
		}
	}
}

func TestRunWithoutWebUIShowsNoAddress(t *testing.T) {
	// An older server says nothing, and one built without the UI says false.
	for _, ui := range []string{"", `,"ui":false`} {
		server := webServer(t, ui, "Succeeded")
		got := runHome(t, sessionConfig(t, server.URL, inHours(1)), nil, "run", webRunID)
		if got.code != clierr.ExitOK || strings.Contains(got.stderr+got.stdout, "/runs/") {
			t.Errorf("ui %q: %+v", ui, got)
		}
	}
}

func TestRunJSONKeepsItsFields(t *testing.T) {
	server := webServer(t, `,"ui":true`, "Succeeded")
	got := runHome(t, sessionConfig(t, server.URL, inHours(1)), nil, "run", webRunID, "-o", "json")
	if got.code != clierr.ExitOK || strings.Contains(got.stderr+got.stdout, "/runs/") {
		t.Errorf("json: %+v", got)
	}
}

func homeWaiting(t *testing.T, role string) result {
	t.Helper()
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		body := `{"items":[]}`
		switch {
		case r.URL.Path == "/api/v1/me":
			body = `{"id":1,"username":"maxim","role":"` + role + `","authMethod":"session"}`
		case r.URL.Path == "/api/v1/environments":
			body = `[]`
		case r.URL.Query().Get("state") == "PendingApproval":
			body = `{"items":[` +
				`{"id":"aaaaaaaa-0000-7000-8000-000000000000","state":"PendingApproval","template":{"name":"restart-web"},"createdBy":{"userId":2},"createdAt":"2026-12-01T00:00:00Z","targets":{}},` +
				`{"id":"bbbbbbbb-0000-7000-8000-000000000000","state":"PendingApproval","createdBy":{"userId":1},"createdAt":"2026-12-01T00:00:00Z","targets":{}}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})

	return runHome(t, sessionConfig(t, server.URL, inHours(1)), nil)
}

func TestHomeSaysWhichRunsWaitForYou(t *testing.T) {
	got := homeWaiting(t, "owner")
	if !strings.Contains(got.stdout, "machinarchy run r-aaaaaaaa") {
		t.Errorf("another person's held run is missing:\n%s", got.stdout)
	}
	if !strings.Contains(got.stdout, "ago  restart-web\n") {
		t.Errorf("the held run is not named:\n%s", got.stdout)
	}
	if strings.Contains(got.stdout, "r-bbbbbbbb") {
		t.Errorf("the owner is asked about their own run:\n%s", got.stdout)
	}
	for _, role := range []string{"operator", "reader"} {
		if got := homeWaiting(t, role); strings.Contains(got.stdout, "r-aaaaaaaa") {
			t.Errorf("a %s is asked to decide:\n%s", role, got.stdout)
		}
	}
}
