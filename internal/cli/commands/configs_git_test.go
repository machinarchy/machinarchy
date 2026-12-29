package commands_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// gitCheckout is a repository with one commit holding web/motd.yaml and a
// symbolic link to it, and an origin address that carries a token.
func gitCheckout(t *testing.T) (dir, commit string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// Keep the machine's own Git settings, and a hook's environment, out.
	for _, name := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(name, "")
		if err := os.Unsetenv(name); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")

	dir = t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet")
	if err := os.Mkdir(filepath.Join(dir, "web"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "web", "motd.yaml"), []byte("committed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("motd.yaml", filepath.Join(dir, "web", "link.yaml")); err != nil {
		t.Fatal(err)
	}
	git("add", "web")
	git("commit", "--quiet", "-m", "first")
	git("remote", "add", "origin", "https://ci:s3cret@git.example/ops.git?key=s3cret")

	return dir, git("rev-parse", "HEAD")
}

func TestConfigsFromGit(t *testing.T) {
	dir, commit := gitCheckout(t)
	file := filepath.Join(dir, "web", "motd.yaml")
	// Neither an uncommitted change nor an uncommitted file is published.
	for name, content := range map[string]string{"motd.yaml": "edited", "new.yaml": "untracked"} {
		if err := os.WriteFile(filepath.Join(dir, "web", name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	type sent struct {
		Document  string            `json:"document"`
		Source    map[string]string `json:"source"`
		IfChanged bool              `json:"ifChanged"`
		Review    *struct {
			URL       string   `json:"url"`
			Approvers []string `json:"approvers"`
		} `json:"review"`
	}
	publish := func(t *testing.T, args ...string) (authResult, []sent) {
		t.Helper()
		server := configsServer(t)
		got := runAuth(t, authRun{config: twoCredentials(t, server)}, append([]string{"configs"}, args...)...)
		var bodies []sent
		for _, write := range configWrites(server) {
			var body sent
			if err := json.Unmarshal([]byte(write[strings.Index(write, "{"):]), &body); err != nil {
				t.Fatal(err)
			}
			bodies = append(bodies, body)
		}

		return got, bodies
	}

	for name, args := range map[string][]string{
		"publish": {"publish", "motd", "--file", file, "--git"},
		"create":  {"create", "motd", "--file", file, "--git"},
	} {
		t.Run(name, func(t *testing.T) {
			got, bodies := publish(t, args...)
			if got.code != 0 || len(bodies) != 1 {
				t.Fatalf("result = %+v, writes %+v", got.result, bodies)
			}
			body := bodies[0]
			if body.Document != "committed" || body.Source["commit"] != commit || body.Source["path"] != "web/motd.yaml" ||
				body.Source["repository"] != "https://git.example/ops.git" || body.IfChanged != (name == "publish") {
				t.Fatalf("sent %+v", body)
			}
		})
	}
	t.Run("nothing changed", func(t *testing.T) {
		// The server answers with revision 2, the one expected.
		got, _ := publish(t, "publish", "motd", "--file", file, "--git")
		if got.code != 0 || !strings.Contains(got.stdout, "Nothing published: revision 2") {
			t.Fatalf("result = %+v", got.result)
		}
	})
	t.Run("a named repository loses its user", func(t *testing.T) {
		_, bodies := publish(t, "publish", "motd", "--file", file, "--git", "--git-repository", "git@git.example:ops.git")
		if len(bodies) != 1 || bodies[0].Source["repository"] != "git.example:ops.git" {
			t.Fatalf("sent %+v", bodies)
		}
	})

	// This server answers without the review, as one from before reviews does.
	for name, command := range map[string]string{"publish": "publish", "create": "create"} {
		t.Run("a review the server drops on "+name, func(t *testing.T) {
			got, bodies := publish(t, command, "motd", "--file", file, "--git",
				"--review-url", "https://git.example/ops/pull/42", "--reviewed-by", "alice", "--reviewed-by", "Bob, B.")
			if got.code == 0 || !strings.Contains(got.stderr, "the review was not recorded") {
				t.Fatalf("result = %+v", got.result)
			}
			if len(bodies) != 1 || bodies[0].Review == nil || bodies[0].Review.URL != "https://git.example/ops/pull/42" ||
				!slices.Equal(bodies[0].Review.Approvers, []string{"alice", "Bob, B."}) {
				t.Fatalf("sent %+v", bodies)
			}
		})
	}

	for name, c := range map[string]struct {
		args []string
		want string
	}{
		"review without git":      {[]string{"--file", file, "--review-url", "https://git.example/1", "--reviewed-by", "alice"}, "need --git"},
		"review without approver": {[]string{"--file", file, "--git", "--review-url", "https://git.example/1"}, "together"},
		"approver without review": {[]string{"--file", file, "--git", "--reviewed-by", "alice"}, "together"},
		"standard input":          {[]string{"--file", "-", "--git"}, "--file FILE"},
		"uncommitted file":        {[]string{"--file", filepath.Join(dir, "web", "new.yaml"), "--git"}, "holds no file web/new.yaml"},
		"symbolic link":           {[]string{"--file", filepath.Join(dir, "web", "link.yaml"), "--git"}, "holds no file"},
		"directory":               {[]string{"--file", filepath.Join(dir, "web"), "--git"}, "holds no file"},
		"unknown commit":          {[]string{"--file", file, "--git", "--git-rev", "nothing"}, "is not a commit"},
		"an option as a rev":      {[]string{"--file", file, "--git", "--git-rev", "--all"}, "is not a commit"},
		"outside a checkout":      {[]string{"--file", documentFile(t, "x"), "--git"}, "not in a Git checkout"},
		"revision without git":    {[]string{"--file", file, "--git-rev", "HEAD"}, "need --git"},
	} {
		t.Run(name, func(t *testing.T) {
			got, bodies := publish(t, append([]string{"publish", "motd"}, c.args...)...)
			if got.code != 2 || !strings.Contains(got.stderr, c.want) || len(bodies) != 0 {
				t.Fatalf("result = %+v, writes %+v; want %q", got.result, bodies, c.want)
			}
		})
	}
}

const documentWithFile = "apiVersion: machinarchy.io/config/v1\nitems:\n  - id: conf\n    type: file\n    spec: {path: /etc/motd, contentFile: "

// The files that a document names are sent beside it, those of the commit with
// --git, and nothing is sent when one of them may not be (ADR-132 §1).
func TestConfigsSendNamedFiles(t *testing.T) {
	dir, _ := gitCheckout(t)
	web := filepath.Join(dir, "web")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(web, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("named.yaml", documentWithFile+"motd.txt}\n")
	write("linked.yaml", documentWithFile+"link.txt}\n")
	write("out.yaml", documentWithFile+"../outside.txt}\n")
	write("motd.txt", "of the commit\n")
	if err := os.WriteFile(filepath.Join(dir, "outside.txt"), []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside.txt", filepath.Join(web, "link.txt")); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "web", "outside.txt"}, {"commit", "--quiet", "-m", "second"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write("motd.txt", "changed since\n")

	named, linked, out := filepath.Join(web, "named.yaml"), filepath.Join(web, "linked.yaml"), filepath.Join(web, "out.yaml")
	for name, c := range map[string]struct {
		args []string
		text string
		want string
	}{
		"create":             {args: []string{"create", "motd", "--file", named}, text: "changed since\n"},
		"publish":            {args: []string{"publish", "motd", "--file", named}, text: "changed since\n"},
		"validate":           {args: []string{"validate", named}, text: "changed since\n"},
		"publish a commit":   {args: []string{"publish", "motd", "--file", named, "--git"}, text: "of the commit\n"},
		"a link out":         {args: []string{"create", "motd", "--file", linked}, want: "in the folder of the file you gave"},
		"a link in a commit": {args: []string{"create", "motd", "--file", linked, "--git"}, want: "a link is not followed"},
		"a name out":         {args: []string{"validate", out}, want: "in the folder of the file you gave"},
		"out of the folder in a commit": {args: []string{"publish", "motd", "--file", out, "--git"},
			want: "in the folder of the file you gave"},
	} {
		t.Run(name, func(t *testing.T) {
			server := configsServer(t)
			got := runAuth(t, authRun{config: twoCredentials(t, server)}, append([]string{"configs"}, c.args...)...)
			writes := strings.Join(configWrites(server), "\n")
			if c.want != "" {
				if got.code != 2 || !strings.Contains(got.stderr, c.want) || !strings.Contains(got.stderr, "yaml:5  item conf") || strings.Contains(writes, "contentFile") {
					t.Fatalf("result = %+v, writes %s", got.result, writes)
				}

				return
			}
			var body struct {
				File  string
				Files []struct{ Name, Text string }
			}
			if i := strings.Index(writes, "{"); got.code != 0 || i < 0 || json.Unmarshal([]byte(writes[i:]), &body) != nil {
				t.Fatalf("result = %+v, writes %s", got.result, writes)
			}
			if body.File != "named.yaml" || len(body.Files) != 1 || body.Files[0].Name != "motd.txt" || body.Files[0].Text != c.text {
				t.Fatalf("sent %+v", body)
			}
		})
	}
	t.Run("standard input has no folder", func(t *testing.T) {
		server := configsServer(t)
		got := execute(t, nil, documentWithFile+"motd.txt}\n", "--config", writeConfig(t, server.URL, "tok"), "configs", "create", "motd", "--file", "-")
		if got.code != 2 || !strings.Contains(got.stderr, "standard input has no folder") || len(configWrites(server)) != 0 {
			t.Fatalf("result = %+v", got)
		}
	})
	t.Run("answers of the server", func(t *testing.T) {
		for answer, want := range map[string]string{
			`{"error":"invalid request","code":"invalid_request"}`: "this server does not know  contentFile",
			`{"error":"1 thing to fix. Nothing was saved.","code":"invalid_request","mistakes":[{"file":"motd.txt","line":0,"thing":"","message":"a private key"}]}`: "a private key",
		} {
			for _, args := range [][]string{{"create", "motd", "--file", named}, {"publish", "motd", "--file", named}, {"validate", named}} {
				base := configsServer(t)
				server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodPost {
						jsonReply(http.StatusBadRequest, answer)(w, r)

						return
					}
					base.Config.Handler.ServeHTTP(w, r)
				})
				got := execute(t, nil, "", append([]string{"--config", writeConfig(t, server.URL, "tok"), "configs"}, args...)...)
				if got.code != 2 || !strings.Contains(got.stderr, want) {
					t.Errorf("%v = %+v, want %q", args, got, want)
				}
			}
		}
	})
}
