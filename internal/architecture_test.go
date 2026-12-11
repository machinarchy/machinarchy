package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/machinarchy/machinarchy/internal/"

// adapters connect the controller to one outside system. Shared types belong
// in internal/domain, and ports in their own package (internal/broker,
// internal/delivery), so an
// adapter never needs to import another one.
var adapters = []string{
	"agentgateway",
	"broker/nats",
	"broker/rabbitmq",
	"delivery/brokered",
	"delivery/database",
	"hostaccess",
	"mailer",
	"store",
	"transport",
}

// allowedAdapterImports lists the reviewed exceptions, by exact package pair.
var allowedAdapterImports = map[[2]string]bool{
	// The gRPC service is the network front of the agent gateway (ADR-059).
	{"transport/grpc", "agentgateway"}: true,
}

// adapterOf returns the adapter a package under internal/ belongs to, or "".
func adapterOf(pkg string) string {
	for _, adapter := range adapters {
		if pkg == adapter || strings.HasPrefix(pkg, adapter+"/") {
			return adapter
		}
	}
	return ""
}

func forbiddenImport(from, to string) bool {
	a, b := adapterOf(from), adapterOf(to)
	return a != "" && b != "" && a != b && !allowedAdapterImports[[2]string{from, to}]
}

func TestForbiddenImport(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"hostaccess", "agentgateway", true},
		{"store/agents", "agentgateway", true},
		{"transport/http/v1/agents", "agentgateway", true},
		{"broker/nats", "broker/rabbitmq", true},
		{"hostaccess/executor", "store", true},
		{"transport/grpc", "agentgateway", false},
		{"store/agents", "store/sqldialect", false},
		{"agentgateway", "broker", false},
		{"hostaccess", "domain/resource", false},
		{"bootstrap", "agentgateway", false},
	} {
		if got := forbiddenImport(tc.from, tc.to); got != tc.want {
			t.Errorf("forbiddenImport(%q, %q) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
}

// TestNoAdapterImportsAnotherAdapter checks every non-test file. Tests may
// compose adapters.
func TestNoAdapterImportsAnotherAdapter(t *testing.T) {
	seen := map[string]bool{}
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		from := path.Dir(filepath.ToSlash(file))
		seen[adapterOf(from)] = true
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			to, ok := strings.CutPrefix(imported, modulePrefix)
			if ok && forbiddenImport(from, to) {
				t.Errorf("%s imports internal/%s: an adapter must not import another adapter", file, to)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A renamed or removed adapter must not leave the rule checking nothing.
	for _, adapter := range adapters {
		if !seen[adapter] {
			t.Errorf("no Go files found for adapter %q; update the list", adapter)
		}
	}
}

// controllerForbidden are the packages that talk to hosts or the network:
// controllers reach them only through the ports in domain/resource (ADR-074 §4).
var controllerForbidden = []string{"agentgateway", "broker", "dispatch", "hostaccess", "mailer", "transport"}

func controllerMayImport(to string) bool {
	for _, forbidden := range controllerForbidden {
		if to == forbidden || strings.HasPrefix(to, forbidden+"/") {
			return false
		}
	}
	return true
}

func TestControllersImportNoAdapterOrTransport(t *testing.T) {
	for _, to := range []string{"dispatch", "dispatch/ssh", "dispatch/probe", "hostaccess", "agentgateway", "transport/grpc", "broker/nats"} {
		if controllerMayImport(to) {
			t.Errorf("controllers must not import internal/%s", to)
		}
	}
	files, err := filepath.Glob("controlmanager/*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no controller files found: %v", err)
	}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				t.Fatal(err)
			}
			if to, ok := strings.CutPrefix(imported, modulePrefix); ok && !controllerMayImport(to) {
				t.Errorf("%s imports internal/%s: controllers do no remote I/O", file, to)
			}
		}
	}
}

// coreMayImport says whether the application core (service, dispatch) may
// import to: it reaches stores, networks and hosts only through ports.
func coreMayImport(from, to string) bool {
	if adapterOf(to) != "" {
		return false
	}
	// The service validates and records; it never speaks SSH.
	return from != "service" || to != "pkg/sshclient"
}

func TestServiceAndDispatchImportNoStoreOrAdapter(t *testing.T) {
	for _, to := range []string{"store/resources", "hostaccess", "hostaccess/executor", "agentgateway", "transport/grpc", "broker/nats", "pkg/sshclient"} {
		if coreMayImport("service", to) {
			t.Errorf("service must not import %s", to)
		}
	}
	for _, root := range []string{"service", "dispatch"} {
		checked := 0
		err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
				return err
			}
			checked++
			parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range parsed.Imports {
				imported, err := strconv.Unquote(spec.Path.Value)
				if err != nil {
					return err
				}
				to, ok := strings.CutPrefix(imported, modulePrefix)
				if !ok {
					to, ok = strings.CutPrefix(imported, strings.TrimSuffix(modulePrefix, "internal/"))
				}
				if ok && !coreMayImport(root, to) {
					t.Errorf("internal/%s imports %s: use a port or a type from internal/domain", file, to)
				}
			}
			return nil
		})
		if err != nil || checked == 0 {
			t.Fatalf("checked %d files under %s: %v", checked, root, err)
		}
	}
}

// TestCodeMapListsEveryFolder keeps README.md complete: one table row per
// top-level folder.
func TestCodeMapListsEveryFolder(t *testing.T) {
	codeMap, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || strings.HasPrefix(name, ".") {
			continue
		}
		row := "\n| [`" + name + "/`](" + name + "/) |"
		if !strings.Contains(string(codeMap), row) {
			t.Errorf("internal/README.md has no row for %q", name)
		}
	}
}

// TestEveryPackageHasAComment checks that each package says what it is for.
func TestEveryPackageHasAComment(t *testing.T) {
	documented := map[string]bool{}
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.PackageClauseOnly|parser.ParseComments)
		if err != nil {
			return err
		}
		dir := path.Dir(filepath.ToSlash(file))
		documented[dir] = documented[dir] || strings.TrimSpace(parsed.Doc.Text()) != ""
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(documented) == 0 {
		t.Fatal("no packages found")
	}
	for dir, ok := range documented {
		if !ok {
			t.Errorf("package internal/%s has no package comment", dir)
		}
	}
}

// maxFileLines is the size limit for a non-test Go file.
const maxFileLines = 600

// oversizedFiles are the files already over maxFileLines, each capped at its
// current length. The list only shrinks: split a file below the limit and
// delete its entry. Never add a file or raise a cap.
var oversizedFiles = map[string]int{
	"bootstrap/runtime.go":                                1019,
	"cli/commands/account/login.go":                       762,
	"cli/commands/assignments/assignments.go":             619,
	"cli/commands/hosts/hostsadd.go":                      792,
	"cli/commands/hosts/hostsgroup.go":                    671,
	"cli/commands/schedules/schedules.go":                 843,
	"cli/profile/config.go":                               607,
	"controlmanager/engine.go":                            806,
	"secrets/secrets.go":                                  607,
	"service/managed_resources.go":                        894,
	"store/resources/store.go":                            1271,
	"transport/http/v1/managedresource/configurations.go": 625,
	"transport/http/v1/managedresource/handler.go":        824,
}

// TestNoFileExceedsSizeLimit keeps files readable: a non-test Go file over
// maxFileLines fails unless it is on the shrinking oversizedFiles list.
func TestNoFileExceedsSizeLimit(t *testing.T) {
	seen := map[string]bool{}
	err := filepath.WalkDir(".", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "testdata" {
			return fs.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		content, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		lines := strings.Count(string(content), "\n")
		rel := filepath.ToSlash(file)
		limit, listed := oversizedFiles[rel]
		seen[rel] = true
		switch {
		case lines <= maxFileLines && listed:
			t.Errorf("internal/%s has %d lines, within %d: remove it from oversizedFiles", rel, lines, maxFileLines)
		case lines > maxFileLines && !listed:
			t.Errorf("internal/%s has %d lines, over %d: split it by responsibility", rel, lines, maxFileLines)
		case listed && lines > limit:
			t.Errorf("internal/%s grew to %d lines (cap %d): split it instead", rel, lines, limit)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for rel := range oversizedFiles {
		if !seen[rel] {
			t.Errorf("oversizedFiles lists internal/%s, which does not exist", rel)
		}
	}
}

// TestCommandPackagesDoNotImportEachOther keeps each CLI command group
// independent: groups share code only through cli/commands/shared, and only
// the registry in cli/commands imports the groups.
func TestCommandPackagesDoNotImportEachOther(t *testing.T) {
	const base = modulePrefix + "cli/commands/"
	dirs, err := filepath.Glob("cli/commands/*")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, dir := range dirs {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || filepath.Base(dir) == "testdata" {
			continue
		}
		name := filepath.Base(dir)
		files, _ := filepath.Glob(filepath.Join(dir, "*.go"))
		for _, file := range files {
			parsed, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, spec := range parsed.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				other, ok := strings.CutPrefix(imported, base)
				if ok && other != "shared" && other != name {
					t.Errorf("%s imports command package %s: move the shared code to cli/commands/shared", file, other)
				}
			}
		}
	}
}
