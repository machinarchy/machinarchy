package service_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
	"github.com/machinarchy/machinarchy/internal/testutil/pgtest"
)

// BenchmarkHostSelectors measures label selectors over large inventories
// (AUDIT A-12). Labels: tier (4 values), zone (100 values) and canary on 1%
// of hosts, so "tier=db,zone=z9" matches 1 in 100.
//
//	go test -run '^$' -bench HostSelectors -benchtime 20x ./internal/service/
//
// PostgreSQL runs too when MACHINARCHY_TEST_POSTGRES_URL is set.
func BenchmarkHostSelectors(b *testing.B) {
	engines := []string{store.EngineSQLite}
	if os.Getenv("MACHINARCHY_TEST_POSTGRES_URL") != "" {
		engines = append(engines, store.EnginePostgres)
	}
	for _, engine := range engines {
		for _, size := range []int{10_000, 50_000} {
			b.Run(fmt.Sprintf("%s/%dk", engine, size/1000), func(b *testing.B) {
				app := seededInventory(b, engine, size)
				ctx := context.Background()
				reader := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleReader}
				b.Run("list page tier=db,zone=z9", func(b *testing.B) {
					for b.Loop() {
						page, err := app.ListHosts(ctx, reader, service.HostQuery{Selector: "tier=db,zone=z9", Limit: 100})
						if err != nil || len(page.Items) != min(100, size/100) {
							b.Fatalf("page: %d items, %v", len(page.Items), err)
						}
					}
				})
				b.Run("preview tier=db,zone=z9", func(b *testing.B) {
					for b.Loop() {
						set, err := app.PreviewTargets(ctx, reader, domain.TargetRule{Selector: "tier=db,zone=z9"})
						if err != nil || len(set.Matched) != size/100 {
							b.Fatalf("preview: %v", err)
						}
					}
				})
				b.Run("preview canary,tier!=batch", func(b *testing.B) {
					for b.Loop() {
						if _, err := app.PreviewTargets(ctx, reader, domain.TargetRule{Selector: "canary,tier!=batch"}); err != nil {
							b.Fatal(err)
						}
					}
				})
				b.Run("list page name=host-4999* (no label: full scan)", func(b *testing.B) {
					for b.Loop() {
						if _, err := app.ListHosts(ctx, reader, service.HostQuery{Selector: "name=host-4999*", Limit: 100}); err != nil {
							b.Fatal(err)
						}
					}
				})
			})
		}
	}
}

// seededInventory opens a store with size hosts written straight into the
// tables (the API path writes audit and outbox rows per host, which would
// make seeding the slow part).
func seededInventory(b *testing.B, engine string, size int) *service.ManagedResourceService {
	b.Helper()
	app, _ := seededStores(b, engine, size)
	return app
}

// seededStores is seededInventory that also returns the stores.
func seededStores(b *testing.B, engine string, size int) (*service.ManagedResourceService, *store.Stores) {
	b.Helper()
	ctx := context.Background()
	config := store.Config{Engine: store.EngineSQLite, EncryptionSecret: "selector-benchmark-secret-long-enough"}
	if engine == store.EnginePostgres {
		config.Engine, config.PostgresURL, config.MaxOpenConns, config.MaxIdleConns = store.EnginePostgres, pgtest.URL(b), 8, 8
	} else {
		dir := b.TempDir()
		if err := os.Chmod(dir, 0o700); err != nil {
			b.Fatal(err)
		}
		config.SQLitePath = filepath.Join(dir, "bench.db")
	}
	stores, err := store.Open(ctx, config)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = stores.Close() })
	began := time.Now()
	tx, err := stores.DB.BeginTx(ctx, nil)
	if err != nil {
		b.Fatal(err)
	}
	const batch = 500
	created := time.Now().UTC().Format(time.RFC3339Nano)
	for start := 0; start < size; start += batch {
		var hostRows, labelRows []string
		for i := start; i < min(start+batch, size); i++ {
			id := fmt.Sprintf("00000000-0000-4000-8000-%012d", i)
			labels := map[string]string{"tier": []string{"web", "db", "cache", "batch"}[i%4], "zone": fmt.Sprintf("z%d", i%100)}
			if i%100 == 0 {
				labels["canary"] = "yes"
			}
			var pairs []string
			for key, value := range labels {
				pairs = append(pairs, fmt.Sprintf("%q:%q", key, value))
				labelRows = append(labelRows, fmt.Sprintf("('%s', 1, '%s', '%s')", id, key, value))
			}
			hostRows = append(hostRows, fmt.Sprintf("('%s', 1, 'host-%05d', '{%s}', 'Managed', 1, 1, 'Active', '%s', '%s')",
				id, i, strings.Join(pairs, ","), created, created))
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO managed_hosts (id, workspace_id, name, labels, desired_presence, generation, revision, phase, created_at, updated_at) VALUES `+
			strings.Join(hostRows, ",")); err != nil {
			b.Fatal(err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO managed_host_labels (host_id, workspace_id, label_key, label_value) VALUES `+
			strings.Join(labelRows, ",")); err != nil {
			b.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		b.Fatal(err)
	}
	if engine == store.EnginePostgres {
		if _, err := stores.DB.ExecContext(ctx, `ANALYZE managed_hosts; ANALYZE managed_host_labels`); err != nil {
			b.Fatal(err)
		}
	} else if _, err := stores.DB.ExecContext(ctx, `ANALYZE`); err != nil {
		b.Fatal(err)
	}
	b.Logf("seeded %d hosts on %s in %s", size, engine, time.Since(began).Round(time.Millisecond))
	app, err := service.NewManagedResourceService(service.ManagedResourceDeps{Hosts: stores.ResourceHosts, Profiles: stores.ResourceProfiles,
		Operations: stores.Operations, ExecutionPolicy: func() domain.ExecutionPolicy { return domain.ExecutionPolicy{} }})
	if err != nil {
		b.Fatal(err)
	}
	return app, stores
}

// BenchmarkPackageSelectors measures package selectors at the 100-host
// benchmark size with 1000 packages each (ADR-070).
//
//	go test -run '^$' -bench PackageSelectors -benchtime 50x ./internal/service/
func BenchmarkPackageSelectors(b *testing.B) {
	engines := []string{store.EngineSQLite}
	if os.Getenv("MACHINARCHY_TEST_POSTGRES_URL") != "" {
		engines = append(engines, store.EnginePostgres)
	}
	const hosts, perHost = 100, 1000
	for _, engine := range engines {
		b.Run(engine, func(b *testing.B) {
			app, stores := seededStores(b, engine, hosts)
			ctx := context.Background()
			inventories := stores.Operations.(resource.HostPackagesRepository)
			packages := make([]resource.HostPackage, perHost)
			for i := range packages {
				packages[i] = resource.HostPackage{Name: fmt.Sprintf("pkg-%04d", i), Version: "1.2.3-4", Architecture: "amd64"}
			}
			for i := range hosts {
				if err := inventories.SaveHostPackages(ctx, resource.HostPackages{WorkspaceID: 1,
					HostID: resource.ID(fmt.Sprintf("00000000-0000-4000-8000-%012d", i)), CollectedAt: time.Now().UTC().Add(-time.Minute),
					Manager: "dpkg", Packages: packages}); err != nil {
					b.Fatal(err)
				}
			}
			if _, err := stores.DB.ExecContext(ctx, "ANALYZE"); err != nil {
				b.Fatal(err)
			}
			reader := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleReader}
			for name, selector := range map[string]string{
				"one name":  "facts.package.pkg-0500=1.*",
				"negation":  "!facts.package.absent",
				"ten names": "facts.package.pkg-0001,facts.package.pkg-0101,facts.package.pkg-0201,facts.package.pkg-0301,facts.package.pkg-0401,facts.package.pkg-0501,facts.package.pkg-0601,facts.package.pkg-0701,facts.package.pkg-0801,facts.package.pkg-0901",
			} {
				b.Run("preview "+name, func(b *testing.B) {
					for b.Loop() {
						set, err := app.PreviewTargets(ctx, reader, domain.TargetRule{Selector: selector})
						if err != nil || len(set.Matched) != hosts {
							b.Fatalf("preview: %v", err)
						}
					}
				})
			}
		})
	}
}

// BenchmarkGroupSelectors measures a rule that reaches 20 groups with 20
// distinct selectors (ADR-071): label selectors, one query each, and name
// wildcards, which no label narrows, in one pass over the inventory.
//
//	go test -run '^$' -bench GroupSelectors -benchtime 20x ./internal/service/
func BenchmarkGroupSelectors(b *testing.B) {
	engines := []string{store.EngineSQLite}
	if os.Getenv("MACHINARCHY_TEST_POSTGRES_URL") != "" {
		engines = append(engines, store.EnginePostgres)
	}
	for _, engine := range engines {
		b.Run(engine, func(b *testing.B) {
			app := seededInventory(b, engine, 10_000)
			ctx := context.Background()
			operator := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOperator}
			for _, kind := range []struct{ name, format string }{
				{"labels", "tier=db,zone=z%d"},
				{"name-wildcards", "name=host-*%02d"},
			} {
				var includes []string
				for i := 1; i < resource.MaxGroupReach; i++ {
					name := fmt.Sprintf("%s-%02d", kind.name, i)
					if _, err := app.CreateHostGroup(ctx, operator, name, resource.HostGroupSpec{Selector: fmt.Sprintf(kind.format, i)}); err != nil {
						b.Fatal(err)
					}
					includes = append(includes, name)
				}
				if _, err := app.CreateHostGroup(ctx, operator, kind.name,
					resource.HostGroupSpec{Selector: fmt.Sprintf(kind.format, 0), Includes: includes}); err != nil {
					b.Fatal(err)
				}
				b.Run("preview 20 "+kind.name, func(b *testing.B) {
					for b.Loop() {
						set, err := app.PreviewTargets(ctx, operator, domain.TargetRule{Groups: []string{kind.name}})
						if err != nil || len(set.Matched) == 0 {
							b.Fatalf("preview: %v", err)
						}
						b.ReportMetric(float64(len(set.Matched)), "hosts")
					}
				})
			}
		})
	}
}
