package commands_test

import (
	"encoding/json"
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
