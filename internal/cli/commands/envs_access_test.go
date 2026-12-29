package commands_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

// An owner chooses the access entry of new hosts (ADR-128 §7); the list shows it.
func TestEnvsAccess(t *testing.T) {
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/environments":
			_, _ = w.Write([]byte(`[{"id":1,"name":"production","description":"","protected":true},{"id":2,"name":"staging","description":"kept","protected":false,"accessProfileId":"p1"}]`))
		case "GET /api/v1/managed/hosts":
			_, _ = w.Write([]byte(`{"items":[]}`))
		case "GET /api/v1/managed/access-profiles":
			_, _ = w.Write([]byte(`{"items":[{"id":"p1","name":"deploy"},{"id":"p2","name":"other"}]}`))
		case "PUT /api/v1/environments/2", "POST /api/v1/environments":
			_, _ = w.Write([]byte(`{"id":2,"name":"staging","description":"kept"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no route","code":"not_found"}`))
		}
	})
	config := seed(t, server.URL, cred.Credential{Kind: cred.KindSession, Secret: "sess-owner"},
		cred.Credential{Kind: cred.KindDeviceToken, Secret: "mch_pat_device-0003", Name: "laptop", Role: "operator"})

	list := runAuth(t, authRun{config: config}, "envs")
	if list.code != 0 || !strings.Contains(list.stdout, "ACCESS OF NEW HOSTS") || strings.Count(list.stdout, "deploy") != 1 {
		t.Errorf("list = %+v", list)
	}
	if got := runAuth(t, authRun{config: config}, "envs", "-o", "json"); !strings.Contains(got.stdout, `"access": "deploy"`) {
		t.Errorf("json = %+v", got)
	}

	for _, args := range [][]string{
		{"envs", "update", "Staging", "--access", "Other"},
		{"envs", "update", "staging", "--no-access"},
		{"envs", "add", "lab", "--access", "other"},
	} {
		if got := runAuth(t, authRun{config: config}, args...); got.code != 0 {
			t.Fatalf("%v = %+v", args, got)
		}
	}
	want := []map[string]any{
		{"to": "PUT", "name": "staging", "description": "kept", "accessProfileId": "p2"},
		{"to": "PUT", "name": "staging", "description": "kept", "accessProfileId": ""},
		{"to": "POST", "name": "lab", "description": "", "accessProfileId": "p2"},
	}
	changes := func() (sent []apiRequest) {
		for _, request := range server.requests {
			if request.Method != http.MethodGet {
				sent = append(sent, request)
			}
		}

		return sent
	}
	sent := changes()
	if len(sent) != len(want) {
		t.Fatalf("sent %+v, want %v", sent, want)
	}
	for i, wanted := range want {
		body := map[string]any{"to": sent[i].Method}
		if err := json.Unmarshal(sent[i].Body, &body); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(body, wanted) || sent[i].Auth != "Bearer sess-owner" {
			t.Errorf("sent %v as %s, want %v as the session", body, sent[i].Auth, wanted)
		}
	}

	for _, refused := range []struct {
		args []string
		code int
	}{
		{[]string{"envs", "update", "staging"}, clierr.ExitUsage},
		{[]string{"envs", "update", "staging", "--access", "deploy", "--no-access"}, clierr.ExitUsage},
		{[]string{"envs", "update", "staging", "--access", "nope"}, clierr.ExitNotFound},
		{[]string{"envs", "update", "nope", "--no-access"}, clierr.ExitNotFound},
		{[]string{"envs", "add", "lab", "--access", "nope"}, clierr.ExitNotFound},
	} {
		if got := runAuth(t, authRun{config: config}, refused.args...); got.code != refused.code {
			t.Errorf("%v = %+v, want exit %d", refused.args, got, refused.code)
		}
	}
	if sent := changes(); len(sent) != len(want) {
		t.Errorf("a refused command sent %+v", sent[len(want):])
	}
}
