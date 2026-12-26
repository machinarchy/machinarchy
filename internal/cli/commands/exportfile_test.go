package commands_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func exportServer(t *testing.T, export api.ImportExport, query ...*string) *apiServer {
	t.Helper()

	return newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		for _, seen := range query {
			*seen = r.URL.RawQuery
		}
		if r.URL.Path != "/api/v1/managed/export" || r.Method != http.MethodGet || r.URL.Query().Get("name") == "nothing" {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))

			return
		}
		_ = json.NewEncoder(w).Encode(export)
	})
}

// export runs the command as somebody who is signed in.
func export(t *testing.T, config string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	got := runAuth(t, authRun{config: config}, append([]string{"export"}, args...)...)

	return got.stdout, got.stderr, got.code
}

func shopExport() api.ImportExport {
	return api.ImportExport{File: api.NamedFile{Name: "shop.yaml", Text: "name: shop\n"}, Files: []api.NamedFile{{Name: "nginx/nginx.conf", Text: "one\n"}},
		LeftOut: []api.ImportLeftOut{{Kind: "host", Name: "db-01\x1b[31m", Env: "staging", Why: "it has no address"}}, Notes: []string{"Secrets are not in the file"}}
}

func TestExport(t *testing.T) {
	var query string
	server := exportServer(t, shopExport(), &query)
	config := twoCredentials(t, server)
	out, errOut, code := export(t, config, "shop")
	if code != 0 || out != "name: shop\n" {
		t.Fatalf("%q %q", out, errOut)
	}
	if !strings.Contains(errOut, "db-01") || strings.Contains(errOut, "\x1b[31m") || !strings.Contains(errOut, "it has no address") || !strings.Contains(errOut, "Secrets are not in the file") {
		t.Errorf("what is left out must be named: %q", errOut)
	}
	if !strings.Contains(query, "name=shop") || !strings.Contains(query, "folder=false") {
		t.Errorf("query %q", query)
	}
	if out, errOut, code = export(t, config, "shop", "-o", "json"); code != 0 || !strings.Contains(out, `"leftOut"`) {
		t.Errorf("%q %q", out, errOut)
	}
	if _, errOut, code = export(t, config, "nothing"); code != clierr.ExitNotFound {
		t.Errorf("an unknown import: %d %s", code, errOut)
	}
}

func TestExportToAFolder(t *testing.T) {
	server := exportServer(t, shopExport())
	config := twoCredentials(t, server)
	dir := filepath.Join(t.TempDir(), "new", "shop")
	read := func(name string) string {
		text, err := os.ReadFile(filepath.Join(dir, name)) // #nosec G304 -- a file of the test
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}

		return string(text)
	}
	out, errOut, code := export(t, config, "shop", "--dir", dir)
	if code != 0 || read("shop.yaml") != "name: shop\n" || read("nginx/nginx.conf") != "one\n" || !strings.Contains(out, "shop.yaml") {
		t.Fatalf("%q %q", out, errOut)
	}
	// The same again changes nothing; a file that differs stays without --force.
	if _, errOut, code = export(t, config, "shop", "--dir", dir); code != 0 {
		t.Fatal(errOut)
	}
	if err := os.WriteFile(filepath.Join(dir, "nginx", "nginx.conf"), []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "shop.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code = export(t, config, "shop", "--dir", dir); code == 0 || !strings.Contains(errOut, "nginx/nginx.conf") || read("nginx/nginx.conf") != "mine\n" || read("shop.yaml") != "" {
		t.Errorf("a file that differs: %s", errOut)
	}
	if _, errOut, code = export(t, config, "shop", "--dir", dir, "--force"); code != 0 || read("nginx/nginx.conf") != "one\n" {
		t.Errorf("--force: %s", errOut)
	}
	if _, errOut, code = export(t, config, "shop", "--force"); code != clierr.ExitUsage {
		t.Errorf("--force without --dir: %s", errOut)
	}
}

// The server cannot make the CLI write outside the folder, or a file that Git
// or a shell obeys.
func TestExportStaysInTheFolder(t *testing.T) {
	outside := t.TempDir()
	for _, name := range []string{"../evil", "/tmp/evil", "a/../../evil", ".git/config", "nginx/.gitattributes", "link/evil", ""} {
		dir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, "link")); err != nil {
			t.Skip("no links here")
		}
		answer := shopExport()
		answer.Files[0].Name = name
		if _, _, code := export(t, twoCredentials(t, exportServer(t, answer)), "shop", "--dir", dir, "--force"); code == 0 {
			t.Errorf("%q was written", name)
		}
		if entries, _ := os.ReadDir(outside); len(entries) > 0 {
			t.Errorf("%q left the folder", name)
		}
		if _, err := os.Stat(filepath.Join(dir, "shop.yaml")); err == nil {
			t.Errorf("%q: nothing may be written when a name is refused", name)
		}
	}
}
