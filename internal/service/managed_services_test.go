package service

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"unsafe"
)

// setDependency replaces a dependency in every service that holds it, as if the
// composition had been built with it.
func setDependency(t testing.TB, s *ManagedResourceService, name string, value any) {
	t.Helper()
	parts := reflect.ValueOf(s).Elem()
	found := false
	for i := range parts.NumField() {
		field := parts.Field(i).Elem().FieldByName(name)
		if !field.IsValid() {
			continue
		}
		next := reflect.Zero(field.Type())
		if value != nil {
			next = reflect.ValueOf(value)
		}
		// The fields are unexported, so reflect alone cannot set them.
		reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem().Set(next)
		found = true
	}
	if !found {
		t.Fatalf("no service depends on %q", name)
	}
}

// Every dependency a service lists is filled in by the composition.
func TestComposedServicesHaveTheirCollaborators(t *testing.T) {
	t.Parallel()
	f := newManagedFixture(t)
	parts := reflect.ValueOf(f.service).Elem()
	for i := range parts.NumField() {
		part := parts.Field(i).Elem()
		for j := range part.NumField() {
			field := part.Field(j)
			if field.Kind() == reflect.Pointer && field.IsNil() {
				t.Errorf("%s.%s is not set", part.Type().Name(), part.Type().Field(j).Name)
			}
		}
	}
}

// One type per aggregate: a service that outgrows this is split, and the
// composition only embeds them.
func TestManagedServicesStaySmall(t *testing.T) {
	t.Parallel()
	const limit = 25
	composed := map[string]bool{"ManagedResourceService": true}
	parts := reflect.TypeOf(ManagedResourceService{})
	for i := range parts.NumField() {
		composed[parts.Field(i).Type.Elem().Name()] = true
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]int{}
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
			if !ok || function.Recv == nil {
				continue
			}
			receiver := function.Recv.List[0].Type
			if star, ok := receiver.(*ast.StarExpr); ok {
				receiver = star.X
			}
			if named, ok := receiver.(*ast.Ident); ok && composed[named.Name] {
				methods[named.Name]++
			}
		}
	}
	if n := methods["ManagedResourceService"]; n != 0 {
		t.Errorf("ManagedResourceService declares %d methods, want them on a service", n)
	}
	for name, n := range methods {
		if n > limit {
			t.Errorf("%s has %d methods, more than %d", name, n, limit)
		}
	}
}
