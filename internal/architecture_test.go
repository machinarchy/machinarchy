package internal_test

import (
	"go/ast"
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

// internalImports returns, for every non-test Go file under root, the
// internal packages it imports (relative to internal/).
func internalImports(t *testing.T, root string) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	err := filepath.WalkDir(root, func(file string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return err
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		found[file] = nil
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if to, ok := strings.CutPrefix(imported, modulePrefix); ok {
				found[file] = append(found[file], to)
			}
		}
		return nil
	})
	if err != nil || len(found) == 0 {
		t.Fatalf("no Go files under %s: %v", root, err)
	}
	return found
}

func underPackage(pkg, root string) bool {
	return pkg == root || strings.HasPrefix(pkg, root+"/")
}

// domainMayImport says whether internal/domain may import to: the domain is
// the innermost layer and imports only itself and platform helpers.
func domainMayImport(to string) bool {
	return underPackage(to, "domain") || underPackage(to, "platform")
}

// allowedDomainImports lists reviewed exceptions, by exact package pair
// (importing directory, imported package). There are none today.
var allowedDomainImports = map[[2]string]bool{}

func TestDomainImportsNoOtherLayer(t *testing.T) {
	for _, tc := range []struct {
		to   string
		want bool
	}{
		{"domain/resource", true},
		{"platform/telemetry", true},
		{"service", false},
		{"store/resources", false},
		{"secrets", false},
		{"domainx", false},
	} {
		if got := domainMayImport(tc.to); got != tc.want {
			t.Errorf("domainMayImport(%q) = %v, want %v", tc.to, got, tc.want)
		}
	}
	for file, imports := range internalImports(t, "domain") {
		for _, to := range imports {
			if !domainMayImport(to) && !allowedDomainImports[[2]string{path.Dir(filepath.ToSlash(file)), to}] {
				t.Errorf("%s imports internal/%s: the domain imports no other layer", file, to)
			}
		}
	}
}

// useCasePackages hold application logic. They reach stores, brokers, hosts
// and networks only through ports, so none imports an adapter.
var useCasePackages = []string{"service", "controlmanager", "dispatch", "eventing", "jobs"}

// allowedUseCaseImports lists reviewed exceptions, by exact package pair
// (importing directory, imported package). There are none today.
var allowedUseCaseImports = map[[2]string]bool{}

func useCaseMayImport(from, to string) bool {
	return adapterOf(to) == "" || allowedUseCaseImports[[2]string{from, to}]
}

func TestUseCasePackagesImportNoAdapter(t *testing.T) {
	for _, tc := range []struct {
		from, to string
		want     bool
	}{
		{"controlmanager", "store/resources", false},
		{"eventing", "broker/nats", false},
		{"jobs/auditanchor", "delivery/database", false},
		{"jobs/factshistory", "domain/resource", true},
		{"dispatch/ssh", "hostaccess", false},
		{"service", "broker", true},
		{"service", "delivery", true},
		{"service", "secrets", true},
	} {
		if got := useCaseMayImport(tc.from, tc.to); got != tc.want {
			t.Errorf("useCaseMayImport(%q, %q) = %v, want %v", tc.from, tc.to, got, tc.want)
		}
	}
	for _, root := range useCasePackages {
		for file, imports := range internalImports(t, root) {
			from := path.Dir(filepath.ToSlash(file))
			for _, to := range imports {
				if !useCaseMayImport(from, to) {
					t.Errorf("%s imports internal/%s: a use-case package reaches adapters through ports", file, to)
				}
			}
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
	"bootstrap/runtime.go":                         967,
	"cli/commands/account/login.go":                762,
	"cli/commands/assignments/assignments.go":      619,
	"cli/commands/hosts/hostsadd.go":               792,
	"cli/commands/hosts/hostsgroup.go":             671,
	"cli/commands/schedules/schedules.go":          843,
	"cli/profile/config.go":                        607,
	"controlmanager/engine.go":                     806,
	"service/managed_resources.go":                 894,
	"transport/http/v1/managedresource/handler.go": 824,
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

// CI skips the real-Host tests for a pull request that changes only the CLI
// (ci.yml, changes), so nothing outside the CLI may import it.
func TestOnlyTheCLIImportsTheCLI(t *testing.T) {
	checked := 0
	err := filepath.WalkDir("..", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(file)
		if d.IsDir() {
			if slash == "../internal/cli" || slash == "../cmd/machinarchy" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		// Of the test files, real-hosts runs only those under test/.
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") && !strings.HasPrefix(slash, "../test/") {
			return nil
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
			if imported == modulePrefix+"cli" || strings.HasPrefix(imported, modulePrefix+"cli/") {
				t.Errorf("%s imports %s: the real-hosts job skips CLI changes", slash, imported)
			}
		}
		return nil
	})
	if err != nil || checked == 0 {
		t.Fatalf("checked %d files: %v", checked, err)
	}
}

// A fuzz function that FUZZ_TARGETS (mk/checks.mk) does not name is never
// fuzzed, and a name without a function passes without running anything.
func TestEveryFuzzFunctionIsAFuzzTarget(t *testing.T) {
	makefile, err := os.ReadFile("../mk/checks.mk")
	if err != nil {
		t.Fatal(err)
	}
	_, list, found := strings.Cut(string(makefile), "\nFUZZ_TARGETS :=")
	if !found {
		t.Fatal("no FUZZ_TARGETS in mk/checks.mk")
	}
	list, _, _ = strings.Cut(list, "\n\n")
	named := map[string]bool{}
	for _, field := range strings.Fields(list) {
		if field != `\` {
			named[field] = true
		}
	}
	err = filepath.WalkDir("..", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "node_modules" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(file, "_test.go") {
			return nil
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			return err
		}
		pkg := strings.TrimPrefix(filepath.ToSlash(filepath.Dir(file)), "../")
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Fuzz") {
				continue
			}
			target := pkg + ":" + fn.Name.Name
			if !named[target] {
				t.Errorf("add %s to FUZZ_TARGETS in mk/checks.mk", target)
			}
			delete(named, target)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for target := range named {
		t.Errorf("FUZZ_TARGETS names %s, which does not exist", target)
	}
}
