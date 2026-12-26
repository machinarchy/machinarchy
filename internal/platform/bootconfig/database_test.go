package bootconfig

import (
	"strings"
	"testing"
	"time"
)

func TestLoadSQLiteDefaults(t *testing.T) {
	setCommonEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("failed to load SQLite defaults: %v", err)
	}

	if cfg.ListenAddr != ":8080" || cfg.Database.Engine != SQLite || cfg.Database.Path != "./data/machinarchy.db" {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
}

func TestLoadPostgresRequirements(t *testing.T) {
	t.Run("missing URL path is rejected", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_DATABASE_ENGINE", "postgres")

		if _, err := Load(); err == nil {
			t.Fatal("expected missing PostgreSQL URL to be rejected")
		}
	})

	t.Run("valid URL path satisfies configuration requirements", func(t *testing.T) {
		setCommonEnv(t)
		t.Setenv("MACHINARCHY_DATABASE_ENGINE", "postgres")
		t.Setenv("MACHINARCHY_DATABASE_URL", "postgres://machinarchy:secret@localhost:5432/machinarchy?sslmode=disable")

		cfg, err := Load()
		if err != nil {
			t.Fatalf("failed to load valid Postgres config: %v", err)
		}

		if cfg.Database.Engine != Postgres || cfg.Database.MaxOpenConns != 20 || cfg.Database.MaxIdleConns != 5 {
			t.Fatalf("unexpected PostgreSQL config: %+v", cfg.Database)
		}
	})
}

// The migration lock holds one connection while the migrations use another, so
// a pool of one would wait for itself.
func TestPostgresNeedsTwoConnections(t *testing.T) {
	for _, tt := range []struct {
		name, open, idle string
		ok               bool
	}{
		{"one, idle connections left at the default", "1", "", false},
		{"one", "1", "1", false},
		{"two", "2", "2", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setCommonEnv(t)
			t.Setenv("MACHINARCHY_DATABASE_ENGINE", "postgres")
			t.Setenv("MACHINARCHY_DATABASE_URL", "postgres://machinarchy:secret@localhost:5432/machinarchy?sslmode=disable")
			t.Setenv("MACHINARCHY_DATABASE_MAX_OPEN_CONNS", tt.open)
			t.Setenv("MACHINARCHY_DATABASE_MAX_IDLE_CONNS", tt.idle)
			_, err := Load()
			if tt.ok {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "MACHINARCHY_DATABASE_MAX_OPEN_CONNS must be at least 2") {
				t.Fatalf("Load = %v, want the setting named", err)
			}
		})
	}
}

func TestSQLiteConnectionLifetimeDefaultsToDisabled(t *testing.T) {
	setCommonEnv(t)

	cfg, err := Load()
	if err != nil {
		t.Fatalf("failed to load configuration: %v", err)
	}

	if cfg.Database.ConnMaxLifetime != 0 {
		t.Fatalf("SQLite connection lifetime = %s, want 0s", cfg.Database.ConnMaxLifetime)
	}
}

func TestLoadDatabaseConnMaxIdleTime(t *testing.T) {
	setCommonEnv(t)
	if cfg, err := Load(); err != nil || cfg.Database.ConnMaxIdleTime != 0 {
		t.Fatalf("SQLite: idle time %v, %v; want 0", cfg.Database.ConnMaxIdleTime, err)
	}
	t.Setenv("MACHINARCHY_DATABASE_ENGINE", "postgres")
	t.Setenv("MACHINARCHY_DATABASE_URL", "postgres://machinarchy:secret@localhost:5432/machinarchy?sslmode=disable")
	if cfg, err := Load(); err != nil || cfg.Database.ConnMaxIdleTime != 5*time.Minute {
		t.Fatalf("PostgreSQL: idle time %v, %v; want 5m", cfg.Database.ConnMaxIdleTime, err)
	}
	for value, want := range map[string]time.Duration{"0s": 0, "90s": 90 * time.Second} {
		t.Setenv("MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME", value)
		if cfg, err := Load(); err != nil || cfg.Database.ConnMaxIdleTime != want {
			t.Fatalf("%s: idle time %v, %v", value, cfg.Database.ConnMaxIdleTime, err)
		}
	}
	for _, value := range []string{"-1s", "soon"} {
		t.Setenv("MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME", value)
		if _, err := Load(); err == nil {
			t.Fatalf("%q was accepted", value)
		}
	}
}

func TestLoadDatabaseMigrationTimeout(t *testing.T) {
	setCommonEnv(t)
	cfg, err := Load()
	if err != nil || cfg.Database.MigrationTimeout != 10*time.Minute || cfg.Database.ConnectTimeout != 5*time.Second {
		t.Fatalf("defaults: migration %v, connect %v, %v", cfg.Database.MigrationTimeout, cfg.Database.ConnectTimeout, err)
	}
	t.Setenv("MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", "45m")
	if cfg, err = Load(); err != nil || cfg.Database.MigrationTimeout != 45*time.Minute {
		t.Fatalf("override: %v, %v", cfg.Database.MigrationTimeout, err)
	}
	for _, bad := range []string{"0s", "-1m", "soon"} {
		t.Setenv("MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", bad)
		if _, err := Load(); err == nil {
			t.Errorf("migration timeout %q accepted", bad)
		}
	}
}
