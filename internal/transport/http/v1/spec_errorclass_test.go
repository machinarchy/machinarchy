package v1_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"testing"

	"github.com/machinarchy/machinarchy/docs"
)

// The API's resource.ErrorClass enum lists every class the controller declares.
// Regenerate with `make api-docs` after adding one.
func TestOpenAPISpecListsEveryErrorClass(t *testing.T) {
	recorder := httptest.NewRecorder()
	docs.SpecHandler().ServeHTTP(recorder, httptest.NewRequest("GET", "/openapi.json", nil))
	var spec struct {
		Components struct {
			Schemas map[string]struct {
				Enum []string `json:"enum"`
			} `json:"schemas"`
		} `json:"components"`
		Definitions map[string]struct {
			Enum []any `json:"enum"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	listed := spec.Components.Schemas["resource.ErrorClass"].Enum
	for _, value := range spec.Definitions["resource.ErrorClass"].Enum {
		if s, ok := value.(string); ok {
			listed = append(listed, s)
		}
	}

	declared := declaredErrorClasses(t)
	slices.Sort(declared)
	slices.Sort(listed)
	if !slices.Equal(declared, listed) {
		t.Fatalf("resource.ErrorClass enum differs from the constants; run make api-docs\ndeclared: %v\nlisted:   %v", declared, listed)
	}
}

// declaredErrorClasses reads the values of the ErrorClass constants from the
// source of the resource package.
func declaredErrorClasses(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob("../../../domain/resource/*.go")
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, file := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(parsed, func(node ast.Node) bool {
			spec, ok := node.(*ast.ValueSpec)
			if !ok {
				return true
			}
			if name, ok := spec.Type.(*ast.Ident); !ok || name.Name != "ErrorClass" {
				return true
			}
			for _, value := range spec.Values {
				literal, ok := value.(*ast.BasicLit)
				if !ok {
					t.Fatalf("%s: an ErrorClass constant must be a string literal", file)
				}
				text, err := strconv.Unquote(literal.Value)
				if err != nil {
					t.Fatal(err)
				}
				values = append(values, text)
			}
			return true
		})
	}
	if len(values) == 0 {
		t.Fatal("no ErrorClass constants found")
	}
	return values
}
