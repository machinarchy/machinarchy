package commands_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPolicies(t *testing.T) {
	const policies = "/api/v1/managed/config-policies"
	policy := `{"id":"p1","name":"limits","latestRevision":2,"createdAt":"2026-12-02T10:00:00Z","createdBy":7}`
	revision := `{"policyId":"p1","number":2,"sha256":"abc","document":{"rules":[{"id":"small","check":"max_targets","limit":20}]},"createdAt":"2026-12-02T10:00:00Z","createdBy":7}`
	file := filepath.Join(t.TempDir(), "limits.yaml")
	if err := os.WriteFile(file, []byte("rules:\n  - {id: a, check: no_enforce}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name   string
		args   []string
		code   int
		writes []string
		want   []string
	}{
		{name: "list", args: []string{"policies"}, want: []string{"limits", "REVISION"}},
		{name: "show", args: []string{"policies", "show", "limits"}, want: []string{"2 of 2", "max_targets"}},
		{name: "revisions", args: []string{"policies", "revisions", "limits"}, want: []string{"PUBLISHED", "user 7"}},
		{name: "create", args: []string{"policies", "create", "limits", "--file", file},
			writes: []string{"POST " + policies}, want: []string{"Created config policy limits"}},
		{name: "publish", args: []string{"policies", "publish", "limits", "--file", file},
			writes: []string{"POST " + policies + "/p1/revisions"}, want: []string{"Published revision 3"}},
		{name: "delete asks first", args: []string{"policies", "delete", "limits"}, code: 2, want: []string{"--yes"}},
		{name: "delete", args: []string{"policies", "delete", "limits", "--yes"}, writes: []string{"DELETE " + policies + "/p1"}},
		{name: "test", args: []string{"policies", "test", "-f", file},
			writes: []string{"POST /api/v1/managed/config-policy-tests"},
			want:   []string{"1 of 3 assignments", "motd", "web-a and 1 more", "2 assignments are not listed"}},
		{name: "create without a file", args: []string{"policies", "create", "limits"}, code: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := configsServer(t)
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + policies:
					jsonReply(http.StatusOK, `{"items":[`+policy+`]}`)(w, r)
				case "POST /api/v1/managed/config-policy-tests":
					jsonReply(http.StatusOK, `{"totalAssignments":3,"blockedAssignments":1,"moreAssignments":2,"assignments":[`+
						`{"name":"base","totalViolations":1,"violations":[{"ruleId":"a","check":"forbidden_path","itemId":"motd"}],`+
						`"totalBlockedHosts":2,"blockedHosts":[{"hostId":"h1","name":"web-a"}]}]}`)(w, r)
				case "POST " + policies:
					jsonReply(http.StatusCreated, policy)(w, r)
				case "GET " + policies + "/limits":
					jsonReply(http.StatusOK, policy)(w, r)
				case "GET " + policies + "/p1/revisions":
					jsonReply(http.StatusOK, `{"items":[`+revision+`]}`)(w, r)
				case "GET " + policies + "/p1/revisions/2":
					jsonReply(http.StatusOK, revision)(w, r)
				case "POST " + policies + "/p1/revisions":
					jsonReply(http.StatusCreated, `{"policyId":"p1","number":3}`)(w, r)
				case "DELETE " + policies + "/p1":
					w.WriteHeader(http.StatusNoContent)
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			})
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			var writes []string
			server.mu.Lock()
			defer server.mu.Unlock()
			for _, request := range server.requests {
				if request.Method != http.MethodGet {
					writes = append(writes, request.Method+" "+request.Path)
				}
			}
			if strings.Join(writes, ",") != strings.Join(tc.writes, ",") {
				t.Errorf("writes = %q, want %q", writes, tc.writes)
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
		})
	}
}
