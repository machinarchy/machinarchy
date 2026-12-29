package bootstrap

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/machinarchy/machinarchy/internal/platform/bootconfig"
	"github.com/machinarchy/machinarchy/internal/testutil/sqlitetest"
)

// forEachEngine runs fn against SQLite and, when MACHINARCHY_TEST_POSTGRES_URL
// is set, PostgreSQL. MACHINARCHY_REQUIRE_POSTGRES_TESTS=1 makes a missing URL
// a failure, as in internal/store contract tests.
func forEachEngine(t *testing.T, fn func(t *testing.T, engine bootconfig.DatabaseEngine)) {
	t.Helper()
	t.Run("sqlite", func(t *testing.T) { fn(t, bootconfig.SQLite) })
	switch {
	case os.Getenv("MACHINARCHY_TEST_POSTGRES_URL") != "":
		t.Run("postgres", func(t *testing.T) { fn(t, bootconfig.Postgres) })
	case os.Getenv("MACHINARCHY_REQUIRE_POSTGRES_TESTS") != "":
		t.Fatal("MACHINARCHY_REQUIRE_POSTGRES_TESTS is set but MACHINARCHY_TEST_POSTGRES_URL is empty")
	default:
		t.Log("PostgreSQL HTTP tests skipped: set MACHINARCHY_TEST_POSTGRES_URL (see CONTRIBUTING.md)")
	}
}

// engineDatabase returns a database config on a fresh SQLite file or an
// isolated PostgreSQL schema that is dropped at cleanup.
func engineDatabase(t *testing.T, engine bootconfig.DatabaseEngine) bootconfig.DatabaseConfig {
	t.Helper()
	if engine == bootconfig.SQLite {
		dir := t.TempDir()
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		sqlitetest.Seed(t, filepath.Join(dir, "m.db"))
		return bootconfig.DatabaseConfig{Engine: bootconfig.SQLite, Path: filepath.Join(dir, "m.db"), ConnectTimeout: time.Second, MaxOpenConns: 1, MaxIdleConns: 1}
	}
	base := os.Getenv("MACHINARCHY_TEST_POSTGRES_URL")
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "postgres" && parsed.Scheme != "postgresql") {
		t.Fatal("MACHINARCHY_TEST_POSTGRES_URL must be a postgres:// URL")
	}
	suffix := make([]byte, 6)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatal(err)
	}
	schema := "http_" + hex.EncodeToString(suffix)
	admin, err := sql.Open("pgx", base)
	if err != nil {
		t.Fatalf("open PostgreSQL admin connection: %v", err)
	}
	if _, err := admin.Exec(`CREATE SCHEMA ` + schema); err != nil {
		_ = admin.Close()
		t.Fatalf("create test schema: %v", err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`)
		_ = admin.Close()
	})
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return bootconfig.DatabaseConfig{Engine: bootconfig.Postgres, URL: parsed.String(), ConnectTimeout: 15 * time.Second, MaxOpenConns: 8, MaxIdleConns: 8}
}

// newEngineServer wires the full API server on engine with a bootstrap owner
// "admin" and the given password.
func newEngineServer(t *testing.T, engine bootconfig.DatabaseEngine, prefix, adminPassword string, change ...func(*bootconfig.Config)) apiClient {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	cfg := bootconfig.Config{
		ListenAddr: "127.0.0.1:0", Environment: bootconfig.Development, SignupEnabled: true, APIDocsEnabled: true,
		SessionSigningKey: prefix + "-operator-token-0123456789abcdef",
		EncryptionSecret:  prefix + "-encryption-secret-0123456789abcdef",
		ShutdownTimeout:   10 * time.Second,
		// The authorization matrix sends hundreds of requests as one user.
		HTTP:           bootconfig.HTTPConfig{RateLimitRPS: 100000, RateLimitBurst: 100000},
		Database:       engineDatabase(t, engine),
		BootstrapAdmin: bootconfig.BootstrapAdminConfig{Username: "admin", Email: "admin@example.test", Password: adminPassword},
	}
	for _, apply := range change {
		apply(&cfg)
	}
	runtime, err := Open(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = runtime.Close() })
	server, err := runtime.NewAPIServer(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Shutdown(context.Background()) })
	return apiClient{t: t, handler: server.Handler(), calls: new(int)}
}
