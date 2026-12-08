package bootconfig

import (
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
