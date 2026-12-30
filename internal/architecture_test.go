package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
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

// platformMayImport says whether internal/platform may import to: platform
// packages are helpers for every layer, so they know the domain and each other.
func platformMayImport(to string) bool {
	return underPackage(to, "domain") || underPackage(to, "platform")
}

func TestPlatformImportsNoOtherLayer(t *testing.T) {
	for to, want := range map[string]bool{"domain": true, "platform/telemetry": true, "dispatch/slots": false, "store": false} {
		if got := platformMayImport(to); got != want {
			t.Errorf("platformMayImport(%q) = %v, want %v", to, got, want)
		}
	}
	for file, imports := range internalImports(t, "platform") {
		for _, to := range imports {
			if !platformMayImport(to) {
				t.Errorf("%s imports internal/%s: platform packages import only the domain and each other", file, to)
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
	"cli/commands/account/login.go":                673,
	"cli/commands/hosts/hostsadd.go":               792,
	"cli/commands/schedules/schedules.go":          824,
	"controlmanager/engine.go":                     806,
	"service/managed_resources.go":                 894,
	"transport/http/v1/managedresource/handler.go": 750,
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

// complexFunctions are the functions that carry a //nolint for gocognit, the
// lint limit on how hard a function is to follow. The list only shrinks: split
// a function below the limit, then delete its directive and its entry. Never
// add one.
var complexFunctions = []string{
	"internal/bootstrap/runtime.go:Runtime.NewControlManager",
	"internal/bootstrap/runtime.go:newConfigurationRuntime",
	"internal/broker/brokertest/brokertest.go:Run",
	"internal/cli/commands/access/accessentries.go:newAccessRotateCommand",
	"internal/cli/commands/account/account.go:runLogout",
	"internal/cli/commands/assignments/assignments_save.go:newAssignmentUpdateCommand",
	"internal/cli/commands/assignments/assignmentsapply.go:runAssignmentApply",
	"internal/cli/commands/audit/audit.go:newAuditExportCommand",
	"internal/cli/commands/compliance/compliancereport.go:printComplianceReport",
	"internal/cli/commands/explain/explain.go:showExplanation",
	"internal/cli/commands/hosts/hostsadd.go:askHostsAdd",
	"internal/cli/commands/hosts/hostsadd.go:runHostsAdd",
	"internal/cli/commands/hosts/hostsgroup.go:newHostsMoveCommand",
	"internal/cli/commands/runs/run.go:executeRun",
	"internal/cli/commands/runs/runactions.go:retryFailed",
	"internal/cli/commands/runs/runshow.go:showHostOutput",
	"internal/cli/commands/schedules/schedules.go:scheduleFlags.applyWork",
	"internal/cli/commands/settings/config.go:printShow",
	"internal/cli/commands/shared/drift.go:NewAssignmentDriftCommand",
	"internal/cli/group/normalise.go:normalise",
	"internal/cli/root.go:newRoot",
	"internal/cli/target/target.go:Parse",
	"internal/controlmanager/host_controller.go:HostController.Reconcile",
	"internal/controlmanager/operation_controller.go:OperationController.progress",
	"internal/controlmanager/resync.go:Engine.resync",
	"internal/dispatch/ssh/attached.go:Adapter.runAttachedTarget",
	"internal/dispatch/ssh/detached.go:Adapter.launchTarget",
	"internal/dispatch/ssh/poller.go:poller.observe",
	"internal/dispatch/ssh/poller.go:poller.pollBatch",
	"internal/domain/resource/config_result.go:DecodeConfigResults",
	"internal/domain/resource/facts.go:HostFacts.Validate",
	"internal/domain/resource/operation.go:Operation.Validate",
	"internal/domain/resource/workflow.go:WorkflowDocument.validate",
	"internal/domain/selector.go:parseRequirement",
	"internal/platform/runtimeconfig/config.go:Config.Validate",
	"internal/secrets/providertest/providertest.go:Run",
	"internal/secrets/secrets.go:Service.RewrapKey",
	"internal/service/managed_compliance_report.go:ConfigReportService.GetComplianceReport",
	"internal/service/managed_config_enforce.go:ConfigEnforcementService.EnforceConfigCheck",
	"internal/service/managed_config_enforce.go:ConfigEnforcementService.enforcementDecision",
	"internal/service/managed_config_plans.go:ConfigPlanService.planConflicts",
	"internal/service/managed_config_plans.go:configReader.configPlanView",
	"internal/service/managed_config_rollout.go:ConfigRolloutService.StepConfigRollout",
	"internal/service/managed_config_rollout.go:ConfigRolloutService.releaseBatch",
	"internal/service/managed_queries.go:HostService.listHosts",
	"internal/service/managed_queries.go:targetResolver.resolveVisibleTargets",
	"internal/service/managed_workflow_plans.go:WorkflowStepService.workflowRunPlans",
	"internal/service/managed_workflow_start.go:WorkflowStepService.startWorkflowSteps",
	"internal/service/managed_workflow_status.go:workflowRunView",
	"internal/service/managed_workflow_step.go:WorkflowStepService.advanceWorkflowRun",
	"internal/service/managed_workflow_step.go:WorkflowStepService.recordWorkflowResults",
	"internal/store/migrator.go:Migrator.Up",
	"internal/store/resources/configs/config_plans.go:Store.CreateConfigPlan",
	"internal/store/resources/configs/config_rollouts.go:Store.CommitConfigRollout",
	"internal/store/resources/configs/config_rollouts.go:Store.CreateConfigRollout",
	"internal/store/resources/configs/config_rollouts.go:Store.GetConfigRollout",
	"internal/store/resources/configs/workflow_runs.go:Store.CommitWorkflowRun",
	"internal/store/resources/configs/workflow_runs.go:Store.CreateWorkflowRun",
	"internal/store/resources/hosts/host_relationships.go:Store.CreateHostRelationship",
	"internal/store/resources/operations/capability.go:Store.StoreAgentResult",
	"internal/store/resources/operations/operations.go:Store.UpdateOperation",
	"internal/store/resources/operations/operations.go:Store.validateOperationTargets",
	"internal/store/resources/operations/outbox.go:Store.Claim",
	"internal/store/resources/operations/rewrap.go:Store.RewrapOperationData",
	"internal/testutil/sshtest/server.go:Server.session",
	"internal/transport/grpc/server.go:Server.commands",
}

var nolintDirective = regexp.MustCompile(`^//\s*nolint\b(?::\s*([\w, -]+))?`)

// silencesGocognit reports whether a comment is a //nolint that covers
// gocognit. One that names no linter covers all of them.
func silencesGocognit(comment string) bool {
	match := nolintDirective.FindStringSubmatch(comment)
	if match == nil {
		return false
	}
	if match[1] == "" {
		return true
	}
	return slices.ContainsFunc(strings.Split(match[1], ","), func(name string) bool {
		name = strings.ToLower(strings.TrimSpace(name))
		return name == "gocognit" || name == "all"
	})
}

// gocognitExceptions returns the functions of a file that are excused from
// gocognit, and the lines of directives that are not on a function. Such a
// directive can excuse more than one function, such as the whole file.
func gocognitExceptions(files *token.FileSet, file *ast.File) (functions []string, strayLines []int) {
	for _, group := range file.Comments {
		for _, comment := range group.List {
			if !silencesGocognit(comment.Text) {
				continue
			}
			line := files.Position(comment.Pos()).Line
			index := slices.IndexFunc(file.Decls, func(decl ast.Decl) bool {
				function, ok := decl.(*ast.FuncDecl)
				return ok && (function.Doc == group || files.Position(function.Pos()).Line == line)
			})
			if index < 0 {
				strayLines = append(strayLines, line)
				continue
			}
			function := file.Decls[index].(*ast.FuncDecl)
			name := function.Name.Name
			if function.Recv != nil {
				name = strings.TrimPrefix(types.ExprString(function.Recv.List[0].Type), "*") + "." + name
			}
			functions = append(functions, name)
		}
	}
	return functions, strayLines
}

func TestGocognitExceptions(t *testing.T) {
	const source = `//nolint:gocognit // the whole file
package sample

//nolint:gocognit // above
func above() {}

// Documented.
//
//nolint:errcheck, gocognit
func (s *store) documented() {}

func trailing() {} //nolint:all

//nolint
func bare() {}

//nolint:errcheck // another linter
func other() {
	//nolint // inside a body
}
`
	files := token.NewFileSet()
	parsed, err := parser.ParseFile(files, "sample.go", source, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	functions, strayLines := gocognitExceptions(files, parsed)
	if want := []string{"above", "store.documented", "trailing", "bare"}; !slices.Equal(functions, want) {
		t.Errorf("functions = %v, want %v", functions, want)
	}
	if want := []int{1, 19}; !slices.Equal(strayLines, want) {
		t.Errorf("stray lines = %v, want %v", strayLines, want)
	}
}

// TestNoNewComplexFunction fails on a gocognit exception that is not on the
// shrinking complexFunctions list. Test files are not held to the limit
// (.golangci.yml), so they are not read.
func TestNoNewComplexFunction(t *testing.T) {
	unused := map[string]bool{}
	for _, name := range complexFunctions {
		unused[name] = true
	}
	err := filepath.WalkDir("..", func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if name == "testdata" || notOurSource(name) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return nil
		}
		files := token.NewFileSet()
		parsed, err := parser.ParseFile(files, file, nil, parser.ParseComments)
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(filepath.ToSlash(file), "../")
		functions, strayLines := gocognitExceptions(files, parsed)
		for _, line := range strayLines {
			t.Errorf("%s:%d: a //nolint that covers gocognit is not on a function: remove it, or name the linters it is for", rel, line)
		}
		for _, function := range functions {
			key := rel + ":" + function
			if !unused[key] {
				t.Errorf("%s is a new gocognit exception: split the function instead", key)
			}
			delete(unused, key)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range unused {
		t.Errorf("complexFunctions lists %s, which has no exception now: remove it", key)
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

// notOurSource names folders of the repository that hold no source of this
// checkout: packages of the web UI, and hidden ones, such as other worktrees
// under .claude.
func notOurSource(name string) bool {
	return name == "node_modules" || name != ".." && strings.HasPrefix(name, ".")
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
			if slash == "../internal/cli" || slash == "../cmd/machinarchy" || notOurSource(d.Name()) {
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
		if d.IsDir() && notOurSource(d.Name()) {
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
