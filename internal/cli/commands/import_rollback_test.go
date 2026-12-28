package commands_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// With --git the commit counts, not what lies in the folder, and the address of
// the repository goes without its token.
func TestImportFromGit(t *testing.T) {
	dir, _ := gitCheckout(t)
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "web", name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid"}, args...)...).CombinedOutput() // #nosec G204 -- the arguments of the test
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}

		return strings.TrimSpace(string(out))
	}
	shop := "name: shop\nconfigs:\n  - name: nginx\n    items:\n      - {id: conf, type: file, spec: {path: /etc/n, contentFile: nginx.conf}}\n"
	write("shop.yaml", shop)
	write("nginx.conf", "committed\n")
	git("add", "web")
	git("commit", "--quiet", "-m", "second")
	commit := git("rev-parse", "HEAD")
	write("nginx.conf", "not committed\n")

	server, requests := importsServer(t, shopList(), nil)
	config := twoCredentials(t, server)
	file := filepath.Join(dir, "web", "shop.yaml")
	if got := runAuth(t, authRun{config: config}, "import", file, "--git", "--yes"); got.code != 0 {
		t.Fatalf("%+v", got.result)
	}
	sent := requests()
	want := api.ConfigSource{Repository: "https://git.example/ops.git", Commit: commit, Path: "web/shop.yaml"}
	if len(sent) != 2 || sent[1].Source == nil || *sent[1].Source != want || sent[1].Files[0].Text != "committed\n" || sent[1].File.Text != shop {
		t.Errorf("sent %+v", sent)
	}
	for _, args := range [][]string{{"import", "-", "--git"}, {"import", file, "--git-rev", "HEAD"}, {"import", file, "--git", "--git-rev", "nope"},
		{"import", filepath.Join(dir, "web", "none.yaml"), "--git"}, {"import", file, "--git", "--git-rev", "HEAD~1"}} {
		if got := runAuth(t, authRun{config: config}, args...); got.code != clierr.ExitUsage {
			t.Errorf("%v: %+v", args, got.result)
		}
	}
	if len(requests()) != 2 {
		t.Error("a refused command asked the server")
	}
}

func TestImportsRollback(t *testing.T) {
	var sent []api.ImportRollback
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		var request api.ImportRollback
		if r.URL.Path != "/api/v1/managed/imports/shop/rollback" || r.Method != http.MethodPost || json.Unmarshal(server.last(t).Body, &request) != nil || request.To == 9 {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))

			return
		}
		sent = append(sent, request)
		if !request.ValidateOnly {
			w.WriteHeader(http.StatusCreated)
		}
		_ = json.NewEncoder(w).Encode(shopList())
	})
	config := twoCredentials(t, server)
	got := runAuth(t, authRun{config: config, terminal: true, stdin: "y\n"}, "imports", "rollback", "shop", "--to", "3")
	if got.code != 0 || !strings.Contains(got.stdout, "Saved shop, number 4.") || !strings.Contains(got.stderr, "Save? [y/N]:") || !strings.Contains(got.stderr, "left     host        web-02") {
		t.Fatalf("%+v", got.result)
	}
	if len(sent) != 2 || !sent[0].ValidateOnly || sent[0].To != 3 || sent[1].To != 3 || sent[1].ValidateOnly || sent[1].ExpectHash != "h1" {
		t.Errorf("sent %+v", sent)
	}
	if got := runAuth(t, authRun{config: config}, "imports", "rollback", "shop", "--to", "3", "--dry-run"); got.code != 0 || len(sent) != 3 || !sent[2].ValidateOnly {
		t.Errorf("--dry-run: %+v, sent %d", got.result, len(sent))
	}
	if got := runAuth(t, authRun{config: config, terminal: true, stdin: "n\n"}, "imports", "rollback", "shop", "--to", "3"); got.code == 0 || len(sent) != 4 {
		t.Errorf("no: %+v, sent %d", got.result, len(sent))
	}
	for want, args := range map[int][]string{clierr.ExitUsage: {"imports", "rollback", "shop"}, clierr.ExitNotFound: {"imports", "rollback", "shop", "--to", "9"}} {
		if got := runAuth(t, authRun{config: config}, args...); got.code != want {
			t.Errorf("%v: %+v", args, got.result)
		}
	}
}
