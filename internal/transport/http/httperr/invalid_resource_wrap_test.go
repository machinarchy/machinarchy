package httperr

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

var formatVerb = regexp.MustCompile(`%[-+# 0-9.*]*[a-zA-Z%]`)

// TestInvalidResourceIsNotFormattedWithAnotherError: the text after
// ErrInvalidResource is shown to the caller (invalidResourceReason), so a
// fmt.Errorf that adds another error through %v, %s or %q would leak a
// library or database message. It must wrap that error with %w (which keeps
// the generic text) or leave it out. ErrInvalidResource itself must be %w.
func TestInvalidResourceIsNotFormattedWithAnotherError(t *testing.T) {
	root := filepath.Join("..", "..", "..") // internal/
	fset := token.NewFileSet()
	var bad []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		file, perr := parser.ParseFile(fset, path, nil, 0)
		if perr != nil {
			return perr
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 || !isSelector(call.Fun, "fmt", "Errorf") {
				return true
			}
			lit, ok := call.Args[0].(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			format, uerr := strconv.Unquote(lit.Value)
			if uerr != nil {
				return true
			}
			args := call.Args[1:]
			hasInvalid := false
			for _, a := range args {
				if mentionsInvalidResource(a) {
					hasInvalid = true
				}
			}
			if !hasInvalid {
				return true
			}
			i := 0
			for _, verb := range formatVerb.FindAllString(format, -1) {
				if verb == "%%" {
					continue
				}
				if i >= len(args) {
					break
				}
				arg := args[i]
				i++
				if verb == "%w" {
					continue
				}
				if mentionsInvalidResource(arg) || looksLikeError(arg) {
					bad = append(bad, fset.Position(call.Pos()).String()+": "+verb+" formats an error next to ErrInvalidResource")
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bad {
		t.Error(b)
	}
}

func isSelector(e ast.Expr, pkg, name string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != name {
		return false
	}
	id, ok := s.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func mentionsInvalidResource(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.Ident:
		return v.Name == "ErrInvalidResource"
	case *ast.SelectorExpr:
		return v.Sel.Name == "ErrInvalidResource"
	}
	return false
}

// looksLikeError matches arguments that are probably errors: identifiers named
// like errors (err, runErr, writeError, e, cause, inner), fields such as
// x.Err or x.Cause, and calls such as x.Err() or errors.Unwrap(x). A call to
// .Error() is text and is not checked. This is by name, not by type.
func looksLikeError(e ast.Expr) bool {
	switch v := e.(type) {
	case *ast.Ident:
		n := v.Name
		switch n {
		case "err", "e", "cause", "inner", "unwrapped":
			return true
		}
		return strings.HasSuffix(n, "Err") || strings.HasSuffix(n, "err") || strings.HasSuffix(n, "Error")
	case *ast.SelectorExpr:
		return isErrorName(v.Sel.Name)
	case *ast.CallExpr:
		if s, ok := v.Fun.(*ast.SelectorExpr); ok {
			return isErrorName(s.Sel.Name) || s.Sel.Name == "Unwrap" || s.Sel.Name == "Join"
		}
	}
	return false
}

func isErrorName(n string) bool {
	return n == "Err" || n == "Cause" || n == "Unwrap"
}
