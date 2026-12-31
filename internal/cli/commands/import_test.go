package commands_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/cred"
)

func shopList() api.ImportResult {
	many := []string{"- worker_processes 2;", "+ worker_processes 4;"}
	for range 12 {
		many = append(many, "+ more")
	}

	return api.ImportResult{Name: "shop", Number: 4, Changes: true, Hash: "h1", Lines: []api.ImportLine{
		{Action: "new", Kind: "host", Name: "web-03", Env: "staging", What: []string{"10.0.1.13"}},
		{Action: "changed", Kind: "host", Name: "web-01", Env: "staging", What: []string{"tag zone=a"}},
		{Action: "changed", Kind: "config", Name: "nginx", What: []string{"item conf"}, Changes: many},
		{Action: "changed", Kind: "assignment", Name: "web-nginx", Env: "staging", What: []string{"version 4 instead of 3"}},
		{Action: "same", Kind: "template", Name: "disk-space"},
		{Action: "left", Kind: "host", Name: "web-02", Env: "staging"},
	}, Afterwards: []api.ImportEffect{{Kind: "schedule", Name: "nightly-check", Hosts: []string{"web-03"}}},
		LeftToDo: []api.ImportTodo{{Kind: "trust", Names: []string{"web-03"}}, {Kind: "prepare", Names: []string{"web-01", "web-03", "web-04"}, Assignments: []string{"web-nginx"},
			Agent: []string{"web-04"}, AgentAssignments: []string{"web-nginx"}, Seen: []api.ImportHostSeen{{Host: "web-01", At: time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)}}}, {Kind: "plan", Names: []string{"web-nginx"}}},
		Notes: []string{"nginx.conf has the line ends of Windows\x1b[31m; it is stored as it is"}}
}

// importsServer answers `import` with list, and a save with what save gives; nil
// saves the list.
func importsServer(t *testing.T, list api.ImportResult, save func(api.ImportRequest) (int, any)) (*apiServer, func() []api.ImportRequest) {
	t.Helper()
	var server *apiServer
	server = newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/managed/imports" || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found","code":"not_found"}`))

			return
		}
		var request api.ImportRequest
		if err := json.Unmarshal(server.last(t).Body, &request); err != nil {
			t.Error(err)
		}
		status, body := http.StatusOK, any(list)
		if save != nil && !request.ValidateOnly {
			status, body = save(request)
		} else if !request.ValidateOnly {
			status = http.StatusCreated
		}
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	})

	return server, func() (all []api.ImportRequest) {
		for _, one := range server.requests {
			var request api.ImportRequest
			if one.Method == http.MethodPost {
				_ = json.Unmarshal(one.Body, &request)
				all = append(all, request)
			}
		}

		return all
	}
}

// shopFolder is the example of ADR-132 §1.
func shopFolder(t *testing.T) (file string) {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{"nginx.conf": "worker_processes 4;\n", "notes.txt": "not named", "shop.yaml": `name: shop
configs:
  - name: nginx
    items:
      - id: conf
        type: file
        spec:
          path: /etc/nginx/nginx.conf
          contentFile: nginx.conf    # in place of content
          mode: "0644"
`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	return filepath.Join(dir, "shop.yaml")
}

func TestImportShowsTheListAndSaves(t *testing.T) {
	server, requests := importsServer(t, shopList(), nil)
	got := runAuth(t, authRun{config: twoCredentials(t, server), terminal: true, stdin: "y\n"}, "import", shopFolder(t))
	if got.code != 0 || !strings.Contains(got.stdout, "Saved shop, number 4.") {
		t.Fatalf("result = %+v", got.result)
	}
	for _, want := range []string{
		"Import shop, number 4\n",
		"  new      host        web-03     10.0.1.13\n",
		"  changed  host        web-01     tag zone=a\n",
		"  changed  config      nginx      item conf\n             - worker_processes 2;\n             + worker_processes 4;\n",
		"… 4 more lines", "--diff",
		"  changed  assignment  web-nginx  version 4 instead of 3\n",
		"  same     1 other\n",
		"  left     host        web-02     not in the file any more, stays: machinarchy hosts remove web-02 --env staging\n",
		"Afterwards, by itself: the schedule nightly-check also runs on web-03\n",
		"No server is changed now.\nSave? [y/N]:",
		"Note: nginx.conf has the line ends of Windows",
		"Left to do:", "machinarchy hosts trust --all-pending", "machinarchy assignments plan web-nginx",
		"Prepare web-01, web-03 for configurations", "\n      machinarchy hosts prepare --for web-nginx --access ENTRY\n", "2026-12-20",
		"web-04 has the agent. An owner gets a command to paste there with:\n      machinarchy hosts prepare --for web-nginx --access ENTRY\n",
	} {
		if !strings.Contains(got.stderr, want) {
			t.Errorf("no %q in:\n%s", want, got.stderr)
		}
	}
	if strings.Contains(got.stderr, "\x1b") {
		t.Errorf("printed %q", got.stderr)
	}
	sent := requests()
	if len(sent) != 2 || !sent[0].ValidateOnly || sent[1].ValidateOnly || sent[1].ExpectHash != "h1" || sent[0].File.Name != "shop.yaml" {
		t.Fatalf("sent %+v", sent)
	}
	if files := sent[1].Files; len(files) != 1 || files[0] != (api.NamedFile{Name: "nginx.conf", Text: "worker_processes 4;\n"}) {
		t.Fatalf("files %+v", files)
	}
	if auth := server.requests[0].Auth; auth != "Bearer pat" {
		t.Errorf("used %q", auth)
	}
}

func TestImportOnlyLooks(t *testing.T) {
	file := shopFolder(t)
	same := api.ImportResult{Name: "shop", Number: 3, Hash: "h", Lines: []api.ImportLine{{Action: "same", Kind: "config", Name: "nginx"}}}
	for name, c := range map[string]struct {
		list   api.ImportResult
		args   []string
		code   int
		stdout string
	}{
		"dry run":                   {shopList(), []string{"--dry-run"}, 0, "Import shop, number 4"},
		"a night's look, a change":  {shopList(), []string{"--dry-run", "--fail-on-changes"}, clierr.ExitPartial, "web-03"},
		"a night's look, no change": {same, []string{"--dry-run", "--fail-on-changes"}, 0, "nothing to save"},
		"all lines":                 {shopList(), []string{"--dry-run", "--diff"}, 0, strings.Repeat("             + more\n", 12)},
		"as a document":             {shopList(), []string{"--dry-run", "-o", "json"}, 0, `"action": "left"`},
		"nothing to save":           {same, nil, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			server, requests := importsServer(t, c.list, nil)
			got := runAuth(t, authRun{config: twoCredentials(t, server)}, append([]string{"import", file}, c.args...)...)
			if got.code != c.code || !strings.Contains(got.stdout, c.stdout) {
				t.Fatalf("result = %+v", got.result)
			}
			if sent := requests(); len(sent) != 1 || !sent[0].ValidateOnly {
				t.Fatalf("sent %+v", sent)
			}
		})
	}
}

func TestImportAsksBeforeItSaves(t *testing.T) {
	guarded := shopList()
	guarded.ConfirmEnvironment = []string{"production"}
	file := shopFolder(t)
	for name, c := range map[string]struct {
		run    authRun
		args   []string
		saves  bool
		stderr string
	}{
		"no":                            {authRun{terminal: true, stdin: "production\n"}, nil, true, `"production" is a protected env`},
		"the wrong name":                {authRun{terminal: true, stdin: "y\n"}, nil, false, "nothing was changed"},
		"a script without the name":     {authRun{}, []string{"--yes"}, false, "--confirm-env"},
		"a script with the name alone":  {authRun{}, []string{"--confirm-env", "production"}, false, "--yes"},
		"a script with both":            {authRun{}, []string{"--yes", "--confirm-env", "production"}, true, ""},
		"a script with an unasked name": {authRun{}, []string{"--yes", "--confirm-env", "staging"}, false, "production"},
		"a script with both and quiet":  {authRun{}, []string{"--yes", "-q", "--confirm-env", "production"}, true, ""},
		"a plan and a dry run":          {authRun{}, []string{"--plan", "--dry-run"}, false, "one of them"},
		"--fail-on-changes with a save": {authRun{}, []string{"--yes", "--fail-on-changes"}, false, "--dry-run"},
		"an example and a file":         {authRun{}, []string{"--example"}, false, "takes none"},
	} {
		t.Run(name, func(t *testing.T) {
			server, requests := importsServer(t, guarded, nil)
			c.run.config = twoCredentials(t, server)
			got := runAuth(t, c.run, append([]string{"import", file}, c.args...)...)
			sent := requests()
			saved := len(sent) == 2 && slices.Equal(sent[1].ConfirmEnvironment, []string{"production"})
			if saved != c.saves || (got.code == 0) != c.saves || !strings.Contains(got.stderr, c.stderr) {
				t.Fatalf("saved %v, result = %+v", saved, got.result)
			}
			if name == "a script with both and quiet" && got.stdout != "4\n" {
				t.Fatalf("printed %q", got.stdout)
			}
		})
	}
}

// ADR-128 §9: everything that is wrong at once, with what only the CLI knows.
func TestImportShowsEveryMistake(t *testing.T) {
	file := shopFolder(t)
	if err := os.Remove(filepath.Join(filepath.Dir(file), "nginx.conf")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(file), "nginx.conf"), []byte("\x00"), 0o600); err != nil {
		t.Fatal(err)
	}
	server := newAPIServer(t, jsonReply(http.StatusBadRequest, `{"error":"2 things to fix. Nothing was saved.","code":"invalid_request","mistakes":[
		{"file":"shop.yaml","line":9,"thing":"configs, nginx, item conf","message":"there is no file \"nginx.conf\" beside shop.yaml"},
		{"file":"shop.yaml","line":8,"thing":"hosts, web-01","message":"there is no \"adddress\" here. Did you mean \"address\"?\u001b[2J"}]}`))
	got := runAuth(t, authRun{config: twoCredentials(t, server)}, "import", file, "--yes")
	want := "Error: 2 things to fix. Nothing was saved.\n\n" +
		"  shop.yaml:8  hosts, web-01\n      there is no \"adddress\" here. Did you mean \"address\"?"
	if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, want) || strings.Contains(got.stderr, "\x1b") ||
		!strings.Contains(got.stderr, "  shop.yaml:9  configs, nginx, item conf\n      nginx.conf: this is not a text file\n") {
		t.Fatalf("result = %+v", got.result)
	}
	got = runAuth(t, authRun{config: twoCredentials(t, server)}, "import", file, "--yes", "-o", "json")
	var document struct{ Error struct{ Message string } }
	if err := json.Unmarshal([]byte(got.stderr), &document); err != nil || !strings.Contains(document.Error.Message, "shop.yaml:9 configs, nginx, item conf: nginx.conf: this is not a text file") {
		t.Fatalf("as JSON = %v, %+v", err, got.result)
	}
}

// A named file that cannot be sent refuses the import, whatever the server says.
func TestImportNeverSavesWithoutANamedFile(t *testing.T) {
	file := shopFolder(t)
	if err := os.Remove(filepath.Join(filepath.Dir(file), "nginx.conf")); err != nil {
		t.Fatal(err)
	}
	server, requests := importsServer(t, shopList(), nil)
	got := runAuth(t, authRun{config: twoCredentials(t, server)}, "import", file, "--yes")
	if got.code != clierr.ExitUsage || len(requests()) != 1 || !strings.Contains(got.stderr, `there is no file "nginx.conf"`) {
		t.Fatalf("result = %+v", got.result)
	}
	text, err := os.ReadFile(shopFolder(t))
	if err != nil {
		t.Fatal(err)
	}
	got = runAuth(t, authRun{config: twoCredentials(t, server), stdin: string(text)}, "import", "-", "--yes")
	if got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "standard input has no folder") {
		t.Fatalf("result = %+v", got.result)
	}
}

func TestImportShowsTheNewListWhenSomethingChanged(t *testing.T) {
	server, requests := importsServer(t, shopList(), func(api.ImportRequest) (int, any) {
		return http.StatusConflict, map[string]any{"error": "something changed since the list was made", "code": "conflict"}
	})
	got := runAuth(t, authRun{config: twoCredentials(t, server)}, "import", shopFolder(t), "--yes")
	if got.code != clierr.ExitConflict || strings.Count(got.stderr, "Import shop, number 4") != 2 || len(requests()) != 3 || strings.Contains(got.stdout, "Saved") {
		t.Fatalf("result = %+v", got.result)
	}
}

func TestImportFromAnOldServerAndTooLarge(t *testing.T) {
	server := newAPIServer(t, jsonReply(http.StatusNotFound, `{"error":"not found","code":"not_found"}`))
	got := runAuth(t, authRun{config: twoCredentials(t, server)}, "import", shopFolder(t), "--yes")
	if got.code != clierr.ExitNotFound || !strings.Contains(got.stderr, "cannot import files") {
		t.Fatalf("result = %+v", got.result)
	}
	before := server.count()
	got = runAuth(t, authRun{config: twoCredentials(t, server)}, "import", documentFile(t, strings.Repeat("#", 1<<20+1)), "--yes")
	if got.code != clierr.ExitUsage || server.count() != before || !strings.Contains(got.stderr, "1 MiB") {
		t.Fatalf("result = %+v", got.result)
	}
}

// Only an owner names an access entry, so the login session is used for such a
// file when there is one. MACHINARCHY_TOKEN, and a token alone, stay as chosen.
func TestImportUsesTheOwnerWhereOnlyAnOwnerMay(t *testing.T) {
	file := documentFile(t, "name: shop\nhosts: [{name: a, address: 10.0.0.1, env: staging, access: deploy}]\n")
	list := shopList()
	for name, c := range map[string]struct {
		env  map[string]string
		only string
		want string
	}{
		"both":                     {nil, "", "Bearer sess"},
		"token alone":              {nil, "token", "Bearer pat"},
		"token in the environment": {map[string]string{"MACHINARCHY_TOKEN": "ci-token"}, "", "Bearer ci-token"},
	} {
		t.Run(name, func(t *testing.T) {
			server, _ := importsServer(t, list, nil)
			config := twoCredentials(t, server)
			if c.only != "" {
				config = seed(t, server.URL, cred.Credential{Kind: cred.KindToken, Secret: "pat"})
			}
			got := runAuth(t, authRun{config: config, env: c.env}, "import", file, "--dry-run")
			if got.code != 0 || server.requests[0].Auth != c.want {
				t.Fatalf("used %q, result = %+v", server.requests[0].Auth, got.result)
			}
		})
	}
}

func TestImportsListAndShow(t *testing.T) {
	number := `{"number":4,"createdAt":"2026-12-26T10:00:00Z","createdBy":{"apiTokenId":7,"userId":1},"new":2,"changed":1,"source":{"repository":"r","commit":"0123456789abcdef","path":"shop.yaml"}}`
	server := newAPIServer(t, func(w http.ResponseWriter, r *http.Request) {
		answers := map[string]string{
			"/api/v1/managed/imports":            `{"items":[{"id":"i1","name":"shop","latest":` + number + `}]}`,
			"/api/v1/managed/imports/shop":       `{"id":"i1","name":"shop","latest":` + number + `,"things":[{"kind":"host","id":"h","name":"web-01","env":"staging","existed":true}]}`,
			"/api/v1/managed/imports/i1/numbers": `{"items":[` + number + `]}`,
		}
		body, ok := answers[r.URL.Path]
		if !ok {
			jsonReply(http.StatusNotFound, `{"error":"not found","code":"not_found"}`)(w, r)

			return
		}
		jsonReply(http.StatusOK, body)(w, r)
	})
	for name, c := range map[string]struct {
		args []string
		code int
		want []string
	}{
		"list":      {nil, 0, []string{"NAME", "shop", "4", "with API token 7"}},
		"quiet":     {[]string{"-q"}, 0, []string{"shop\n"}},
		"show":      {[]string{"show", "shop"}, 0, []string{"0123456789ab", "web-01", "staging", "THERE BEFORE"}},
		"show json": {[]string{"show", "shop", "-o", "json"}, 0, []string{`"numbers"`, `"things"`}},
		"no such":   {[]string{"show", "other"}, clierr.ExitNotFound, []string{`no import "other"`}},
	} {
		t.Run(name, func(t *testing.T) {
			got := runAuth(t, authRun{config: twoCredentials(t, server)}, append([]string{"imports"}, c.args...)...)
			for _, want := range c.want {
				if got.code != c.code || !strings.Contains(got.stdout+got.stderr, want) {
					t.Fatalf("no %q: %+v", want, got.result)
				}
			}
		})
	}
}

func TestImportExampleAndOtherWords(t *testing.T) {
	config := filepath.Join(t.TempDir(), "absent.yaml")
	if got := execute(t, nil, "", "--config", config, "import", "--example"); got.code != 0 || !strings.Contains(got.stdout, "name: shop") || got.stderr != "" {
		t.Fatalf("result = %+v", got)
	}
	for _, c := range [][]string{{"apply", "-f", "shop.yaml"}, {"install", "shop.yaml"}, {"upgrade", "--install", "shop", "shop.yaml"}} {
		if got := execute(t, nil, "", append([]string{"--config", config}, c...)...); got.code != clierr.ExitUsage || !strings.Contains(got.stderr, "machinarchy import shop.yaml") {
			t.Errorf("%v: %+v", c, got)
		}
	}
	if got := execute(t, nil, "", "--config", config, "upgrade"); !strings.Contains(got.stderr, "machinarchy import FILE") {
		t.Errorf("result = %+v", got)
	}
}

// A server from before the last lists were kept names the hosts only.
func TestImportLeftToPrepareFromAnOlderServer(t *testing.T) {
	list := shopList()
	list.LeftToDo = []api.ImportTodo{{Kind: "prepare", Names: []string{"web-03"}}}
	server, _ := importsServer(t, list, nil)
	got := runAuth(t, authRun{config: twoCredentials(t, server), terminal: true, stdin: "y\n"}, "import", shopFolder(t))
	if !strings.Contains(got.stderr, "machinarchy assignments allow-list web-nginx") || strings.Contains(got.stderr, "--for") {
		t.Errorf("printed %q", got.stderr)
	}
}
