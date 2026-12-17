package commands_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTemplates(t *testing.T) {
	const templates = "/api/v1/managed/run-templates"
	const operations = "/api/v1/managed/operations"
	template := `{"id":"t1","name":"restart","description":"restart a unit` + hostile + `","latestRevision":2,"createdAt":"2026-12-02T10:00:00Z","createdBy":7}`
	revision := func(targets string) string {
		return `{"templateId":"t1","number":2,"spec":{"program":"systemctl","args":[{"value":"restart"},` +
			`{"param":{"name":"unit","type":"unit"}}],"timeoutSeconds":90` + targets + `},"createdAt":"2026-12-02T10:00:00Z","createdBy":7}`
	}
	dir := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	file := write("restart.yaml", "program: systemctl\nargs:\n  - value: restart\n  - param: {name: unit, type: unit}\n")
	misspelt := write("misspelt.yaml", "program: systemctl\ntimeout: 5\n")
	run := []string{"run", "--template", "restart", "--param", "unit=nginx", "--yes", "--confirm-env", "production", "--detach"}
	cases := []struct {
		name    string
		targets string
		args    []string
		code    int
		posts   []string
		want    []string
	}{
		{name: "list", args: []string{"templates"}, want: []string{"restart", "REVISION"}},
		{name: "show", args: []string{"templates", "show", "restart"}, want: []string{"2 of 2", "program: systemctl"}},
		{name: "create", args: []string{"templates", "create", "restart", "--file", file},
			posts: []string{templates + ` "program":"systemctl"`}, want: []string{"Created template restart"}},
		{name: "a misspelt key is refused", args: []string{"templates", "create", "restart", "--file", misspelt}, code: 2, want: []string{"timeout"}},
		{name: "publish", args: []string{"templates", "publish", "restart", "--file", file},
			posts: []string{templates + `/t1/revisions "expectedRevision":2`}, want: []string{"Published revision 3"}},
		{name: "delete asks first", args: []string{"templates", "delete", "restart"}, code: 2, want: []string{"--yes"}},
		{name: "delete", args: []string{"templates", "delete", "restart", "--yes"}, want: []string{"Deleted template restart"}},
		{name: "run on named hosts", args: append(append([]string{}, run...), "--on", "web-01"),
			posts: []string{operations + ` "template":{"ref":"t1","revision":2,"values":{"unit":"nginx"},"detach":true}`},
			want:  []string{"systemctl restart nginx", "template restart, revision 2"}},
		{name: "run on the default target", targets: `,"targets":{"include":["web-01"]}`, args: run,
			posts: []string{operations + ` "targets":{"include":["web-01"]}`}},
		{name: "no default target", args: run, code: 2, want: []string{"--on"}},
		{name: "an env does not limit the default target", targets: `,"targets":{"all":true}`,
			args: append(append([]string{}, run...), "--env", "staging"), code: 2, want: []string{"--on"}},
		{name: "a value is missing", args: []string{"run", "--template", "restart", "--on", "web-01"}, code: 2, want: []string{"--param unit=VALUE"}},
		{name: "a program is refused", args: []string{"run", "--template", "restart", "--on", "web-01", "--", "uptime"}, code: 2},
		{name: "a parameter needs a template", args: []string{"run", "--on", "web-01", "--param", "unit=x", "--", "uptime"}, code: 2},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			base := configsServer(t)
			server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.Method + " " + r.URL.Path {
				case "GET " + templates:
					jsonReply(http.StatusOK, `{"items":[`+template+`]}`)(w, r)
				case "POST " + templates:
					jsonReply(http.StatusCreated, template)(w, r)
				case "GET " + templates + "/restart":
					jsonReply(http.StatusOK, template)(w, r)
				case "GET " + templates + "/t1/revisions/2":
					jsonReply(http.StatusOK, revision(tc.targets))(w, r)
				case "POST " + templates + "/t1/revisions":
					jsonReply(http.StatusCreated, `{"templateId":"t1","number":3}`)(w, r)
				case "DELETE " + templates + "/t1":
					w.WriteHeader(http.StatusNoContent)
				case "POST " + operations + "/preview":
					jsonReply(http.StatusOK, `{"hosts":[{"metadata":{"id":"h1","name":"web-01"}}],"targetsHash":"x"}`)(w, r)
				case "POST " + operations:
					jsonReply(http.StatusAccepted, `{"id":"9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10","status":{"state":"Queued"}}`)(w, r)
				default:
					base.Config.Handler.ServeHTTP(w, r)
				}
			})
			result := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok")}, tc.args...)...)
			all := result.stdout + result.stderr
			if result.code != tc.code {
				t.Fatalf("exit %d, want %d:\n%s", result.code, tc.code, all)
			}
			var posts []string
			server.mu.Lock()
			defer server.mu.Unlock()
			for _, request := range server.requests {
				if request.Method == http.MethodPost && request.Path != operations+"/preview" {
					posts = append(posts, request.Path+" "+string(request.Body))
				}
			}
			if len(posts) != len(tc.posts) {
				t.Fatalf("posts = %q, want %q", posts, tc.posts)
			}
			for i, want := range tc.posts {
				path, part, _ := strings.Cut(want, " ")
				if !strings.HasPrefix(posts[i], path+" ") || !strings.Contains(posts[i], part) {
					t.Errorf("post = %q, want %q", posts[i], want)
				}
			}
			for _, want := range tc.want {
				if !strings.Contains(all, want) {
					t.Errorf("missing %q in:\n%s", want, all)
				}
			}
			if strings.Contains(all, "\x1b[2J") || strings.Contains(all, "\u202e") {
				t.Errorf("unsanitized output:\n%s", all)
			}
		})
	}
}
