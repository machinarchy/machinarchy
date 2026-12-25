package bootstrap

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// Every role's service is built from these, so none can run without the
// configured approval policy, the target policy, environments or secrets.
func TestManagedResourceServicesShareTheirDependencies(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	sqlitetest.Seed(t, filepath.Join(dir, "control.db"))
	policy := domain.RunApprovalPolicy{MinTargets: 3, Programs: []string{"reboot"}, TTL: time.Minute}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	runtime, err := OpenControlManager(ctx, bootconfig.Config{
		Database:         bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "control.db"), ConnectTimeout: time.Second},
		EncryptionSecret: "control-manager-test-secret-that-is-at-least-32-bytes", RunApproval: policy,
	})
	if err != nil {
		t.Fatalf("OpenControlManager(): %v", err)
	}
	defer func() {
		if err := runtime.Close(); err != nil {
			t.Errorf("close runtime: %v", err)
		}
	}()

	deps := runtime.managedResourceDeps()
	if !reflect.DeepEqual(deps.RunApproval, policy) {
		t.Errorf("approval = %+v, want %+v", deps.RunApproval, policy)
	}
	for name, set := range map[string]bool{
		"secret reader": deps.Secrets != nil && runtime.secrets != nil, "environments": deps.Environments != nil,
		"target policy": deps.TargetPolicy != nil, "identities": deps.Identities != nil, "member grants": deps.MemberGrants != nil, "agent bindings": deps.AgentBindings != nil,
	} {
		if !set {
			t.Errorf("no shared %s", name)
		}
	}
	if _, err := runtime.newManagedResourceService(); err != nil {
		t.Fatal(err)
	}
}

// A second construction site could leave a role without a shared dependency.
func TestManagedResourceServiceHasOneConstructionSite(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	var sites []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(node ast.Node) bool {
			if selector, ok := node.(*ast.SelectorExpr); ok && selector.Sel.Name == "NewManagedResourceService" {
				sites = append(sites, set.Position(selector.Pos()).String())
			}
			return true
		})
	}
	if len(sites) != 1 {
		t.Fatalf("NewManagedResourceService is used at %v, want only newManagedResourceService", sites)
	}
}
