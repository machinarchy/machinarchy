package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

// Accounts are shown by name to who may list the members, and by number to
// who may not; the caller always knows their own name (114.2).
func TestPeopleAreNamed(t *testing.T) {
	const trace = `{"assignmentId":"a1","revision":{"configurationId":"c1","number":2,"sha256":"abc","createdAt":"2026-12-09T08:00:00Z","createdBy":1},` +
		`"plan":{"id":"p1","createdAt":"2026-12-09T09:30:00Z","createdBy":{"userId":2}},"applies":[{"createdAt":"2026-12-09T10:00:00Z","createdBy":{"userId":2,"apiTokenId":7}}],"auditIncluded":true}`
	run := func(t *testing.T, listMembers bool, args ...string) (authResult, []string) {
		t.Helper()
		var asked []string
		base := configsServer(t)
		server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/api/v1/managed/config-plans/p1/provenance":
				jsonReply(http.StatusOK, trace)(w, r)
			case "/api/v1/members":
				asked = append(asked, "members")
				if !listMembers || r.Header.Get("Authorization") != "Bearer sess" {
					jsonReply(http.StatusForbidden, `{"code":"forbidden","message":"no"}`)(w, r)

					return
				}
				jsonReply(http.StatusOK, `[{"id":1,"username":"olena`+hostile+`"},{"id":2,"username":"petro"},{"id":7,"username":"ivan"}]`)(w, r)
			case "/api/v1/me":
				asked = append(asked, "me")
				jsonReply(http.StatusOK, `{"id":2,"username":"petro"}`)(w, r)
			default:
				base.Config.Handler.ServeHTTP(w, r)
			}
		})
		got := runAuth(t, authRun{config: twoCredentials(t, server)}, args...)
		if strings.ContainsAny(got.stdout, "\x1b\u202e") {
			t.Errorf("unsanitized output: %q", got.stdout)
		}

		return got, asked
	}

	t.Run("an owner sees names", func(t *testing.T) {
		got, asked := run(t, true, "trace", "plan", "p1")
		for _, want := range []string{" by olena", " by petro\n", "by petro with API token 7"} {
			if got.code != 0 || !strings.Contains(got.stdout, want) {
				t.Errorf("lacks %q: %+v", want, got)
			}
		}
		if len(asked) != 1 {
			t.Errorf("asked %v, want the members once", asked)
		}
	})
	t.Run("who may not list members sees the number", func(t *testing.T) {
		got, _ := run(t, false, "trace", "plan", "p1")
		if got.code != 0 || !strings.Contains(got.stdout, " by user 1") || !strings.Contains(got.stdout, " by petro\n") {
			t.Errorf("got %+v", got)
		}
	})
	t.Run("json keeps the number and asks nothing more", func(t *testing.T) {
		got, asked := run(t, true, "trace", "plan", "p1", "-o", "json")
		if got.code != 0 || !strings.Contains(got.stdout, `"userId": 2`) || strings.Contains(got.stdout, "petro") || len(asked) != 0 {
			t.Errorf("asked %v, got %+v", asked, got)
		}
	})
	t.Run("another command", func(t *testing.T) {
		got, _ := run(t, true, "configs", "revisions", "motd")
		if got.code != 0 || strings.Contains(got.stdout, "user ") {
			t.Errorf("got %+v", got)
		}
	})
}
