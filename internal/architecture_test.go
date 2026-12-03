package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const modulePrefix = "github.com/machinarchy/machinarchy/internal/"

// adapters connect the controller to one outside system. Shared types belong
// in internal/domain, and ports in their own package (internal/broker), so an
// adapter never needs to import another one.
var adapters = []string{
	"agentgateway",
	"broker/memory",
	"broker/nats",
	"broker/rabbitmq",
	"hostaccess",
	"mailer",
	"store",
	"transport",
}

// allowedAdapterImports lists the reviewed exceptions, by exact package pair.
var allowedAdapterImports = map[[2]string]bool{
	// The gRPC service is the network front of the agent gateway (ADR-059).
	{"transport/grpcserver", "agentgateway"}: true,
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
		{"hostaccess/collector", "store", true},
		{"transport/grpcserver", "agentgateway", false},
		{"store/agents", "store/sqlx", false},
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
