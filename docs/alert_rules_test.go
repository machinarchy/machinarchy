package docs_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

type alertRule struct {
	Record      string            `yaml:"record"`
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	Annotations map[string]string `yaml:"annotations"`
}

var (
	promString   = regexp.MustCompile(`"[^"]*"`)
	promMatchers = regexp.MustCompile(`\{[^}]*\}`)
	promGrouping = regexp.MustCompile(`\b(?:by|without|on|ignoring)\s*\([^)]*\)`)
	promName     = regexp.MustCompile(`\b[a-zA-Z_][a-zA-Z0-9_:]*\b(\s*\()?`)
)

// metricNames returns the names that a PromQL expression reads: what is left
// when strings, labels, functions and keywords are gone.
func metricNames(expr string) (names []string) {
	for _, drop := range []*regexp.Regexp{promString, promMatchers, promGrouping} {
		expr = drop.ReplaceAllString(expr, " ")
	}
	for _, match := range promName.FindAllStringSubmatch(expr, -1) {
		if match[1] == "" && !slices.Contains([]string{"and", "or", "unless", "bool", "offset"}, match[0]) {
			names = append(names, match[0])
		}
	}
	return names
}

// metricSource holds the parts of metric names in one package.
type metricSource struct {
	subsystems map[string]bool
	literals   map[string]bool // every string
	whole      map[string]bool // strings in files that set no subsystem
}

func readMetricSources(t *testing.T) map[string]metricSource {
	t.Helper()
	sources := map[string]metricSource{}
	err := filepath.WalkDir("../internal", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(file.Imports, func(i *ast.ImportSpec) bool {
			return i.Path.Value == `"github.com/prometheus/client_golang/prometheus"`
		}) {
			return nil
		}
		source, ok := sources[filepath.Dir(path)]
		if !ok {
			source = metricSource{subsystems: map[string]bool{}, literals: map[string]bool{}, whole: map[string]bool{}}
			sources[filepath.Dir(path)] = source
		}
		var found []string
		hasSubsystem := false
		ast.Inspect(file, func(node ast.Node) bool {
			switch node := node.(type) {
			case *ast.KeyValueExpr:
				if key, ok := node.Key.(*ast.Ident); ok && key.Name == "Subsystem" {
					hasSubsystem = true
					if value, ok := node.Value.(*ast.BasicLit); ok {
						source.subsystems[strings.Trim(value.Value, `"`)] = true
					}
				}
			case *ast.BasicLit:
				if value, err := strconv.Unquote(node.Value); err == nil && node.Kind == token.STRING {
					found = append(found, value)
				}
			}
			return true
		})
		for _, value := range found {
			source.literals[value] = true
			if !hasSubsystem {
				source.whole[value] = true
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return sources
}

// hasMetric says whether a package of the server builds the metric: under its
// full name, or from the namespace, perhaps a subsystem, and the rest.
func hasMetric(sources map[string]metricSource, name string) bool {
	for _, suffix := range []string{"", "_bucket", "_sum", "_count"} {
		family, ok := strings.CutSuffix(name, suffix)
		rest, ours := strings.CutPrefix(family, "machinarchy_")
		if !ok || !ours {
			continue
		}
		for _, source := range sources {
			if source.literals[family] || source.whole[rest] {
				return true
			}
			for subsystem := range source.subsystems {
				if end, ok := strings.CutPrefix(rest, subsystem+"_"); ok && source.literals[end] {
					return true
				}
			}
		}
	}
	return false
}

// The alert rules read only metrics that the server has, promtool has a test
// for each alert, and each is in the runbook and links to where it goes on.
func TestAlertRules(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		content, err := os.ReadFile(name) // #nosec G304 -- fixed names, and pages the rules link to
		if err != nil {
			t.Fatal(err)
		}
		return string(content)
	}
	var rules struct {
		Groups []struct {
			Rules []alertRule `yaml:"rules"`
		} `yaml:"groups"`
	}
	if err := yaml.Unmarshal([]byte(read("../deployments/prometheus/machinarchy.rules.yml")), &rules); err != nil {
		t.Fatal(err)
	}
	tests := read("../deployments/prometheus/machinarchy.rules_test.yml")
	runbook := read("operator/runbook.md")
	sources := readMetricSources(t)

	// The Go client of Prometheus adds these two to every process.
	known := map[string]bool{"go_goroutines": true, "process_resident_memory_bytes": true}
	for _, group := range rules.Groups {
		for _, rule := range group.Rules {
			if rule.Record != "" {
				known[rule.Record] = true
			}
		}
	}
	alerts := 0
	for _, group := range rules.Groups {
		for _, rule := range group.Rules {
			names := metricNames(rule.Expr)
			if len(names) == 0 {
				t.Errorf("%s%s reads no metric", rule.Record, rule.Alert)
			}
			for _, name := range names {
				if !known[name] && !hasMetric(sources, name) {
					t.Errorf("%s%s reads %s, which the server does not have", rule.Record, rule.Alert, name)
				}
			}
			if rule.Alert == "" {
				continue
			}
			alerts++
			if !strings.Contains(tests, `alertname="`+rule.Alert+`"`) {
				t.Errorf("%s has no test in machinarchy.rules_test.yml", rule.Alert)
			}
			if !strings.Contains(runbook, "\n| `"+rule.Alert+"` |") {
				t.Errorf("%s has no line in the runbook", rule.Alert)
			}
			link, ok := strings.CutPrefix(rule.Annotations["runbook_url"], "https://github.com/machinarchy/machinarchy/blob/main/docs/operator/")
			file, anchor, _ := strings.Cut(link, "#")
			if !ok || !filepath.IsLocal(file) || !parsePage(read("operator/" + file)).anchors[anchor] {
				t.Errorf("%s links to %q, which is no heading", rule.Alert, rule.Annotations["runbook_url"])
			}
		}
	}
	if alerts == 0 {
		t.Error("no alert found")
	}
	if hasMetric(sources, "machinarchy_no_such_metric_total") || hasMetric(sources, "machinarchy_oldest_seconds") {
		t.Error("the check finds metrics that do not exist")
	}
}
