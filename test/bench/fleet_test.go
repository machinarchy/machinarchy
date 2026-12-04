// Package bench holds the 100-host fleet benchmarks (ROADMAP Ph2/4/5).
//
//	go test -run '^$' -bench Fleet100 -benchtime 5x ./test/bench/
//
// They run on SQLite. Set MACHINARCHY_TEST_POSTGRES_URL (postgres:// URL of a
// disposable server) to run on PostgreSQL instead; each fleet gets its own
// schema, dropped afterwards.
//
// They measure control-plane cost only: real stores, services and operation
// worker, but a fake SSH connector and host checker with zero network time.
// Remote latency is added on top of these numbers, never included in them.
package bench

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/hostaccess"
	"github.com/machinarchy/machinarchy/internal/operationworker"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/service"
	"github.com/machinarchy/machinarchy/internal/store"
)

const fleetSize = 100

type allowResolution struct{}

func (allowResolution) AuthorizeSecretResolution(context.Context, secrets.ResolutionRequest) error {
	return nil
}

type fakeChecker struct{}

func (fakeChecker) ReconcileHost(context.Context, *resource.Host) (resource.HostObservation, error) {
	return resource.HostObservation{Conditions: []resource.Condition{
		{Type: "Ready", Status: resource.ConditionTrue, Reason: "Ready"},
		{Type: "Reachable", Status: resource.ConditionTrue, Reason: "Reachable"},
	}}, nil
}

type fakeConnector struct{}

func (fakeConnector) Verify(context.Context, *resource.Host, *resource.AccessProfileRevision) error {
	return nil
}

func (fakeConnector) Execute(context.Context, *resource.Host, *resource.AccessProfileRevision, string, []string) (hostaccess.Result, error) {
	return hostaccess.Result{Stdout: "ok\n"}, nil
}

// postgresConfig creates a throwaway schema on the server at base and returns
// a store config bound to it.
func postgresConfig(b *testing.B, base, secret string) store.Config {
	b.Helper()
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		b.Fatal("MACHINARCHY_TEST_POSTGRES_URL must be a postgres:// URL")
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		b.Fatal(err)
	}
	schema := "bench_" + hex.EncodeToString(suffix)
	admin, err := sql.Open("pgx", base)
	if err != nil {
		b.Fatal(err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		_ = admin.Close()
		b.Fatalf("create bench schema: %v", err)
	}
	b.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		_ = admin.Close()
	})
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return store.Config{Engine: store.EnginePostgres, PostgresURL: parsed.String(), EncryptionSecret: secret,
		MaxOpenConns: 8, MaxIdleConns: 8, ConnectTimeout: 15 * time.Second}
}

type fleet struct {
	stores  *store.Stores
	app     *service.ManagedResourceService
	owner   domain.Principal
	profile *resource.AccessProfile
}

func newFleet(b *testing.B) *fleet {
	b.Helper()
	ctx := context.Background()
	dir := b.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		b.Fatal(err)
	}
	cfg := store.Config{Engine: store.EngineSQLite, SQLitePath: filepath.Join(dir, "fleet.db"),
		EncryptionSecret: "fleet-benchmark-secret-long-enough-for-keys"}
	if base := os.Getenv("MACHINARCHY_TEST_POSTGRES_URL"); base != "" {
		cfg = postgresConfig(b, base, cfg.EncryptionSecret)
	}
	stores, err := store.Open(ctx, cfg)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = stores.Close() })
	user, err := stores.Users.CreateUser(ctx, "owner", "owner@example.test", "hash")
	if err != nil {
		b.Fatal(err)
	}
	if err := stores.Users.UpdateWorkspaceMemberRole(ctx, user.WorkspaceID, user.ID, domain.RoleOwner); err != nil {
		b.Fatal(err)
	}
	owner := domain.Principal{UserID: user.ID, WorkspaceID: user.WorkspaceID, Role: domain.RoleOwner}
	secretService, err := secrets.New(stores.Management, &secrets.LocalProvider{KeyID: "k1", Key: bytes.Repeat([]byte{3}, 32)}, allowResolution{})
	if err != nil {
		b.Fatal(err)
	}
	policy := domain.ExecutionPolicy{Enabled: true, AllowAny: true}
	app, err := service.NewManagedResourceService(stores.ResourceHosts, stores.ResourceProfiles, stores.Operations,
		func() domain.ExecutionPolicy { return policy }, secretService)
	if err != nil {
		b.Fatal(err)
	}
	app.UseEnvironments(stores.Environments)
	app.UseHostChecker(fakeChecker{})
	secret, err := secretService.Create(ctx, owner, secrets.Input{Name: "fleet", Purpose: secrets.PurposeSSHCredential, Value: "pw"})
	if err != nil {
		b.Fatal(err)
	}
	profile, err := app.CreateAccessProfile(ctx, owner, "fleet", "", resource.AccessProfileSpec{Connector: resource.ConnectorSSH,
		Username: "deploy", Authentication: resource.AuthenticationPassword,
		Credential: resource.SecretReference{ID: secret.ID, Version: secret.CurrentVersion}, Enabled: true})
	if err != nil {
		b.Fatal(err)
	}
	return &fleet{stores: stores, app: app, owner: owner, profile: profile}
}

// hosts returns n host creations named prefix-NNN, bound to the profile.
func (f *fleet) hosts(prefix string, n int) []service.HostCreate {
	out := make([]service.HostCreate, n)
	for i := range out {
		out[i] = service.HostCreate{Name: fmt.Sprintf("%s-%03d", prefix, i), Labels: map[string]string{"tier": "web"},
			Spec: resource.HostSpec{Presence: resource.PresenceManaged, AccessProfileID: f.profile.ID, ProfileRevision: 1,
				AccessTarget: resource.HostAccessTarget{Endpoint: fmt.Sprintf("192.0.2.%d:22", i+1), Trust: []string{"SHA256:bench"}}}}
	}
	return out
}

func (f *fleet) register(b *testing.B, prefix string) {
	b.Helper()
	res, err := f.app.CreateHostsBatch(context.Background(), f.owner, f.hosts(prefix, fleetSize), false)
	if err != nil || res.Created != fleetSize {
		b.Fatalf("register: created %d, %v", res.Created, err)
	}
}

// percentiles reports p50/p95/p99 of the samples as ms metrics.
func percentiles(b *testing.B, unit string, samples []time.Duration) {
	b.Helper()
	slices.Sort(samples)
	at := func(p float64) float64 {
		return float64(samples[min(len(samples)-1, int(p*float64(len(samples))))]) / float64(time.Millisecond)
	}
	b.ReportMetric(at(0.50), "p50-"+unit+"-ms")
	b.ReportMetric(at(0.95), "p95-"+unit+"-ms")
	b.ReportMetric(at(0.99), "p99-"+unit+"-ms")
}

// resources reports heap in use and goroutines after the run.
func resources(b *testing.B) {
	b.Helper()
	var m runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&m)
	b.ReportMetric(float64(m.HeapInuse)/(1<<20), "heap-MiB")
	b.ReportMetric(float64(runtime.NumGoroutine()), "goroutines")
}

func BenchmarkFleet100(b *testing.B) {
	engine := "SQLite"
	if os.Getenv("MACHINARCHY_TEST_POSTGRES_URL") != "" {
		engine = "PostgreSQL"
	}
	b.Logf("environment: %s/%s, %d CPU, %s, %s, fake connector (no network)", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version(), engine)
	ctx := context.Background()

	b.Run("import", func(b *testing.B) {
		f := newFleet(b)
		var runs []time.Duration
		i := 0
		for b.Loop() {
			batch := f.hosts(fmt.Sprintf("imp%d", i), fleetSize)
			i++
			began := time.Now()
			res, err := f.app.CreateHostsBatch(ctx, f.owner, batch, false)
			runs = append(runs, time.Since(began))
			if err != nil || res.Created != fleetSize {
				b.Fatalf("import: created %d, %v", res.Created, err)
			}
		}
		percentiles(b, "run", runs)
		resources(b)
	})

	b.Run("list", func(b *testing.B) {
		f := newFleet(b)
		f.register(b, "web")
		var runs []time.Duration
		for b.Loop() {
			began := time.Now()
			page, err := f.app.ListHosts(ctx, f.owner, service.HostQuery{Selector: "tier=web", Limit: fleetSize})
			runs = append(runs, time.Since(began))
			if err != nil || len(page.Items) != fleetSize {
				b.Fatalf("list: %d items, %v", len(page.Items), err)
			}
		}
		percentiles(b, "run", runs)
		resources(b)
	})

	b.Run("check", func(b *testing.B) {
		f := newFleet(b)
		f.register(b, "web")
		page, err := f.app.ListHosts(ctx, f.owner, service.HostQuery{Limit: fleetSize})
		if err != nil || len(page.Items) != fleetSize {
			b.Fatalf("list: %d items, %v", len(page.Items), err)
		}
		var hosts []resource.ID
		for _, h := range page.Items {
			hosts = append(hosts, h.Metadata.ID)
		}
		var checks []time.Duration
		for b.Loop() {
			// Ten checks at a time, like an operator scripting `hosts check`.
			var mu sync.Mutex
			var wg sync.WaitGroup
			sem := make(chan struct{}, 10)
			for _, id := range hosts {
				wg.Add(1)
				sem <- struct{}{}
				go func() {
					defer wg.Done()
					defer func() { <-sem }()
					began := time.Now()
					if _, err := f.app.CheckHost(ctx, f.owner, id); err != nil {
						b.Error(err)
					}
					mu.Lock()
					checks = append(checks, time.Since(began))
					mu.Unlock()
				}()
			}
			wg.Wait()
		}
		percentiles(b, "check", checks)
		resources(b)
	})

	b.Run("execute", func(b *testing.B) {
		f := newFleet(b)
		f.register(b, "web")
		queue, ok := f.stores.Operations.(resource.OperationQueueRepository)
		if !ok {
			b.Fatal("operation store has no queue")
		}
		policy := domain.ExecutionPolicy{Enabled: true, AllowAny: true}
		worker, err := operationworker.New(operationworker.Dependencies{Operations: f.stores.Operations, Queue: queue,
			Hosts: f.stores.ResourceHosts, Profiles: f.stores.ResourceProfiles, Outbox: f.stores.Outbox, Connector: fakeConnector{},
			ExecutionPolicy: func() domain.ExecutionPolicy { return policy }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, 4)
		if err != nil {
			b.Fatal(err)
		}
		workerCtx, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- worker.Start(workerCtx) }()
		b.Cleanup(func() { stop(); <-done })

		rule := domain.TargetRule{Selector: "tier=web"}
		var runs []time.Duration
		for b.Loop() {
			began := time.Now()
			op, err := f.app.SubmitOperationForRule(ctx, f.owner, rule, "", service.TaskRequest{Task: resource.ExecTask([]string{"uptime"}, false, 30), Concurrency: 10})
			if err != nil {
				b.Fatal(err)
			}
			deadline := time.Now().Add(60 * time.Second)
			for {
				cur, err := f.stores.Operations.GetOperation(ctx, f.owner.WorkspaceID, op.ID)
				if err != nil {
					b.Fatal(err)
				}
				if cur.IsTerminal() {
					if cur.Status.State != resource.OperationSucceeded || len(cur.Status.Targets) != fleetSize {
						b.Fatalf("operation ended %s with %d targets", cur.Status.State, len(cur.Status.Targets))
					}
					break
				}
				if time.Now().After(deadline) {
					b.Fatal("operation did not finish in 60s")
				}
				time.Sleep(5 * time.Millisecond)
			}
			runs = append(runs, time.Since(began))
		}
		percentiles(b, "run", runs)
		resources(b)
	})
}
