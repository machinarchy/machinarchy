package commands_test

import (
	"net/http"
	"strings"
	"testing"
)

func TestAssignmentDecisions(t *testing.T) {
	const blocked = `{"id":"d2","path":"manual_apply","outcome":"blocked","decidedAt":"2026-12-02T10:00:00Z",` +
		`"policies":[{"policyId":"p1","name":"no-etc","revision":2},{"policyId":"p2","name":"old","revision":1,"notEvaluated":true}],` +
		`"violations":[{"policyId":"p1","name":"no-etc","revision":2,"ruleId":"etc\u001b[31m","itemId":"motd"},` +
		`{"policyId":"p1","name":"no-etc","revision":2,"ruleId":"etc\u001b[31m","itemId":"hosts"}],"totalViolations":2,` +
		`"hosts":[{"hostId":"h1","name":"web-a","blocked":true},{"hostId":"h2","name":"web-b","blocked":false}]}`
	const allowed = `{"id":"d1","path":"rollout_batch","outcome":"allowed","decidedAt":"2026-12-01T10:00:00Z",` +
		`"policies":[{"policyId":"p1","name":"no-etc","revision":1}],"violations":[],"hosts":[{"hostId":"h1","name":"web-a"}]}`
	cases := []struct {
		name  string
		args  []string
		reply string
		want  []string
	}{
		{name: "table", reply: "[" + blocked + "," + allowed + "]", want: []string{"manual_apply", "blocked", "1 of 2: web-a",
			"old r1 cannot be read", "no-etc r2 rule etc", "rollout_batch", "allowed", "0 of 1", "no-etc r1"}},
		{name: "json", args: []string{"-o", "json"}, reply: "[" + blocked + "]", want: []string{`"itemId": "hosts"`, `"web-b"`}},
		{name: "none", reply: "[]", want: []string{"No decisions"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := configsServer(t)
			var assignment string
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch {
				case strings.HasSuffix(r.URL.Path, "/decisions"):
					assignment = r.URL.Path
					jsonReply(http.StatusOK, tc.reply)(w, r)
				case r.URL.Path == "/api/v1/managed/config-assignments/web-motd":
					jsonReply(http.StatusOK, `{"id":"a1","name":"web-motd"}`)(w, r)
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			})
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok"),
				"assignments", "decisions", "web-motd"}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != 0 {
				t.Fatalf("exit %d:\n%s", result.code, all)
			}
			if assignment != "/api/v1/managed/config-assignments/a1/decisions" {
				t.Fatalf("asked %q", assignment)
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
			if strings.Contains(result.stdout, "\x1b") {
				t.Errorf("unsanitized output: %q", result.stdout)
			}
		})
	}
}
