package v1_test

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// specOperation is one operation of docs/api/swagger.json, as far as
// TestOpenAPISpecMatchesHandlers compares it.
type specOperation struct {
	Parameters []struct {
		Name string `json:"name"`
		In   string `json:"in"`
	} `json:"parameters"`
	Responses map[string]struct {
		Headers map[string]any `json:"headers"`
	} `json:"responses"`
}

// handlerFacts is what a handler's source says about its answers.
type handlerFacts struct {
	success  map[int]bool    // 2xx codes it can answer
	queries  map[string]bool // query parameters it reads
	readBody bool            // it decodes a request body
	location bool            // it sets Location
}

// packageSource is the parsed non-test source of one handler package.
type packageSource struct {
	functions map[string]*ast.FuncDecl // functions by name
	methods   map[string]*ast.FuncDecl // methods by "Receiver.name"
}

func parsePackage(t *testing.T, directory string) packageSource {
	t.Helper()
	source := packageSource{functions: map[string]*ast.FuncDecl{}, methods: map[string]*ast.FuncDecl{}}
	files, err := filepath.Glob(filepath.Join(directory, "*.go"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no Go files in %s: %v", directory, err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, declaration := range file.Decls {
			function, ok := declaration.(*ast.FuncDecl)
			switch {
			case !ok || function.Body == nil:
			case function.Recv == nil:
				source.functions[function.Name.Name] = function
			default:
				source.methods[receiverType(function)+"."+function.Name.Name] = function
			}
		}
	}
	return source
}

func receiverType(function *ast.FuncDecl) string {
	kind := function.Recv.List[0].Type
	if pointer, ok := kind.(*ast.StarExpr); ok {
		kind = pointer.X
	}
	if name, ok := kind.(*ast.Ident); ok {
		return name.Name
	}
	return ""
}

// facts reads function and everything it uses from its own package.
func (s packageSource) facts(function *ast.FuncDecl) handlerFacts {
	found := handlerFacts{success: map[int]bool{}, queries: map[string]bool{}}
	s.collect(function, &found, map[*ast.FuncDecl]bool{})
	return found
}

func (s packageSource) collect(function *ast.FuncDecl, found *handlerFacts, seen map[*ast.FuncDecl]bool) {
	if function == nil || seen[function] {
		return
	}
	seen[function] = true
	receiver := ""
	if function.Recv != nil && len(function.Recv.List[0].Names) == 1 {
		receiver = function.Recv.List[0].Names[0].Name
	}
	ast.Inspect(function.Body, func(node ast.Node) bool {
		switch node := node.(type) {
		case *ast.Ident:
			s.collect(s.functions[node.Name], found, seen)
		case *ast.SelectorExpr:
			if owner, ok := node.X.(*ast.Ident); ok && receiver != "" && owner.Name == receiver {
				s.collect(s.methods[receiverType(function)+"."+node.Sel.Name], found, seen)
			}
		case *ast.IndexExpr: // c.QueryParams()["name"]
			if call, ok := node.X.(*ast.CallExpr); ok && calledName(call) == "QueryParams" {
				addLiteral(found.queries, node.Index)
			}
		case *ast.KeyValueExpr: // withStatus{status: http.StatusOK}
			addSuccess(found.success, node.Value, false)
		case *ast.CallExpr:
			found.addCall(node)
		}
		return true
	})
}

func (f *handlerFacts) addCall(call *ast.CallExpr) {
	name := calledName(call)
	switch {
	case name == "QueryParam":
		addLiteral(f.queries, call.Args[0])
	case strings.HasPrefix(name, "query") && len(call.Args) > 1:
		addLiteral(f.queries, call.Args[1])
	case name == "Decode" && len(call.Args) == 2:
		f.readBody = true
	case name == "Set" && len(call.Args) == 2:
		if key, ok := call.Args[0].(*ast.SelectorExpr); ok && key.Sel.Name == "HeaderLocation" {
			f.location = true
		}
	}
	for _, argument := range call.Args {
		addSuccess(f.success, argument, name == "JSON" || name == "NoContent")
	}
}

func calledName(call *ast.CallExpr) string {
	switch called := call.Fun.(type) {
	case *ast.Ident:
		return called.Name
	case *ast.SelectorExpr:
		return called.Sel.Name
	}
	return ""
}

func addLiteral(names map[string]bool, expression ast.Expr) {
	if literal, ok := expression.(*ast.BasicLit); ok && literal.Kind == token.STRING {
		if name, err := strconv.Unquote(literal.Value); err == nil {
			names[name] = true
		}
	}
}

// successCodes are the 2xx names of net/http that a handler may use.
var successCodes = map[string]int{"StatusOK": http.StatusOK, "StatusCreated": http.StatusCreated,
	"StatusAccepted": http.StatusAccepted, "StatusNoContent": http.StatusNoContent}

func addSuccess(codes map[int]bool, expression ast.Expr, literals bool) {
	switch value := expression.(type) {
	case *ast.SelectorExpr:
		if code, ok := successCodes[value.Sel.Name]; ok {
			codes[code] = true
		}
	case *ast.BasicLit:
		if code, err := strconv.Atoi(value.Value); literals && err == nil && code >= 200 && code < 300 {
			codes[code] = true
		}
	}
}

// TestOpenAPISpecMatchesHandlers holds docs/api/swagger.json to the source of
// the handlers: the success codes, the query parameters, and the answers that
// the server gives before a handler runs (413, 415 and 429). Fix the
// annotations above the handler and run `make api-docs`.
func TestOpenAPISpecMatchesHandlers(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]specOperation `json:"paths"`
	}
	readSpec(t, &spec)
	packages := map[string]packageSource{}
	checked := 0
	for _, route := range apiRoutes() {
		operation, ok := spec.Paths[route.specPath][strings.ToLower(route.Method)]
		if !ok {
			continue // TestOpenAPISpecCoversEveryRoute reports it.
		}
		// ".../v1/managedresource.(*Handler).DeleteHost-fm"
		path, method, ok := strings.Cut(strings.TrimSuffix(route.Name, "-fm"), ".(*")
		if !ok {
			t.Errorf("%s %s: handler %q is not a method, so its answers cannot be compared", route.Method, route.specPath, route.Name)
			continue
		}
		directory := filepath.Base(path)
		if _, ok := packages[directory]; !ok {
			packages[directory] = parsePackage(t, directory)
		}
		source := packages[directory]
		handler := source.methods[strings.Replace(method, ").", ".", 1)]
		if handler == nil {
			t.Errorf("%s %s: no source for handler %q", route.Method, route.specPath, route.Name)
			continue
		}
		for _, problem := range differences(operation, source.facts(handler)) {
			t.Errorf("%s %s: %s", route.Method, route.specPath, problem)
		}
		checked++
	}
	if checked < 150 {
		t.Fatalf("compared %d routes, want at least 150", checked)
	}
}

func differences(operation specOperation, facts handlerFacts) []string {
	var problems []string
	documented := map[int]bool{}
	for text := range operation.Responses {
		if code, err := strconv.Atoi(text); err == nil && code >= 200 && code < 300 {
			documented[code] = true
		}
	}
	if !maps.Equal(documented, facts.success) {
		problems = append(problems, fmt.Sprintf("documents success %v, the handler answers %v",
			slices.Sorted(maps.Keys(documented)), slices.Sorted(maps.Keys(facts.success))))
	}
	queries, body := map[string]bool{}, false
	for _, parameter := range operation.Parameters {
		switch parameter.In {
		case "query":
			queries[parameter.Name] = true
		case "body":
			body = true
		}
	}
	if !maps.Equal(queries, facts.queries) {
		problems = append(problems, fmt.Sprintf("documents query parameters %v, the handler reads %v",
			slices.Sorted(maps.Keys(queries)), slices.Sorted(maps.Keys(facts.queries))))
	}
	if body != facts.readBody {
		problems = append(problems, fmt.Sprintf("documents a body: %v, the handler reads one: %v", body, facts.readBody))
	}
	for _, code := range []string{"413", "415"} {
		if _, ok := operation.Responses[code]; ok != facts.readBody {
			problems = append(problems, fmt.Sprintf("documents %s: %v, the handler reads a body: %v", code, ok, facts.readBody))
		}
	}
	if _, ok := operation.Responses["429"].Headers["Retry-After"]; !ok {
		problems = append(problems, "does not document 429 with Retry-After, which the rate limit answers")
	}
	if _, ok := operation.Responses["202"].Headers["Location"]; ok != facts.location {
		problems = append(problems, fmt.Sprintf("documents Location on 202: %v, the handler sets it: %v", ok, facts.location))
	}
	return problems
}

// TestSpecComparisonSeesDifferences shows that the comparison is not blind.
func TestSpecComparisonSeesDifferences(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "sample.go", `package sample
func (h *Handler) Sample(c echo.Context) error {
	if c.QueryParam("a") == "" || c.QueryParams()["b"] == nil { return h.other(c) }
	return h.store.Unrelated(c, queryInt(c, "limit", nil))
}
func (h *Handler) other(c echo.Context) error { return write(c, http.StatusCreated) }
func (h *Handler) Unrelated(c echo.Context) error { return c.NoContent(204) }
func write(c echo.Context, status int) error {
	if status == http.StatusNoContent { return c.JSON(200, nil) }
	c.Response().Header().Set(echo.HeaderLocation, "x")
	return jsonbody.Decode(c, nil)
}`, 0)
	if err != nil {
		t.Fatal(err)
	}
	source := packageSource{functions: map[string]*ast.FuncDecl{}, methods: map[string]*ast.FuncDecl{}}
	for _, declaration := range file.Decls {
		function := declaration.(*ast.FuncDecl)
		if function.Recv == nil {
			source.functions[function.Name.Name] = function
		} else {
			source.methods["Handler."+function.Name.Name] = function
		}
	}
	got := source.facts(source.methods["Handler.Sample"])
	if !maps.Equal(got.success, map[int]bool{200: true, 201: true}) ||
		!maps.Equal(got.queries, map[string]bool{"a": true, "b": true, "limit": true}) || !got.readBody || !got.location {
		t.Fatalf("facts = %+v", got)
	}
	if problems := differences(specOperation{}, got); len(problems) != 7 {
		t.Fatalf("an empty description has %d problems, want 7: %q", len(problems), problems)
	}
}
