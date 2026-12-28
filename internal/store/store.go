// Package store opens the configured database (SQLite or PostgreSQL), applies
// the embedded schema, and assembles the dialect-neutral repositories:
// accounts, managed resources, runtime configuration and secrets.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/auditanchor"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/secrets"
	"github.com/machinarchy/machinarchy/internal/store/accounts"
	"github.com/machinarchy/machinarchy/internal/store/agents"
	"github.com/machinarchy/machinarchy/internal/store/postgres"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/internal/store/runtimeconfig"
	secretstore "github.com/machinarchy/machinarchy/internal/store/secrets"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/sqlite"
)

// Database engine identifiers.
const (
	EngineSQLite   = "sqlite"
	EnginePostgres = "postgres"
)

// Config contains the configuration required to initialize the storage layer.
type Config struct {
	Engine          string
	SQLitePath      string
	PostgresURL     string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnectTimeout  time.Duration
	// MigrationTimeout bounds schema migrations at startup (default 10 min);
	// ConnectTimeout covers only connecting and session setup.
	MigrationTimeout time.Duration
	// StatementTimeout ends any single statement that runs longer, in the
	// database (PostgreSQL statement_timeout; the SQLite busy timeout). Keep
	// it below the request deadline (AUDIT Q-20). Zero: no limit, and the
	// SQLite default busy timeout.
	StatementTimeout time.Duration
	// ConnMaxIdleTime, LockTimeout and IdleTransactionTimeout are described at
	// postgres.Config. SQLite has no such limits. Zero: no limit.
	ConnMaxIdleTime        time.Duration
	LockTimeout            time.Duration
	IdleTransactionTimeout time.Duration
	EncryptionSecret       string
	// Keys is the root of trust for Operation data (AUDIT S-07). Nil builds
	// the built-in local provider from EncryptionSecret, as bootstrap does.
	Keys secrets.KeyProvider
	// Logger is the process logger; each repository adds its own component
	// attribute to it. Nil takes slog.Default().
	Logger *slog.Logger
}

func (c Config) logger(component string) *slog.Logger {
	root := c.Logger
	if root == nil {
		root = slog.Default()
	}
	return root.With("component", component)
}

// Stores provides access to the configured persistence backends and manages
// their lifecycle.
type Stores struct {
	DB     *sql.DB
	engine string
	// Keys is the key provider shared by the Secret Store and Operation data.
	Keys             secrets.KeyProvider
	Users            domain.UserStore
	Invitations      domain.InvitationStore
	Access           domain.AccessStore
	MemberGrants     domain.MemberGrantStore
	Sessions         domain.SessionStore
	LoginThrottle    domain.LoginThrottleStore
	SecondFactors    domain.SecondFactorStore
	Environments     domain.EnvironmentStore
	Audit            domain.AuditStore
	AuthzDenials     domain.AuthzDenialStore
	TokenRejections  domain.TokenRejectionStore
	AuditAnchors     auditanchor.Store
	ResourceHosts    resource.HostStore
	ResourceProfiles ProfileBackend
	Operations       OperationBackend
	Outbox           eventing.OutboxStore
	ResourceLeases   resource.LeaseStore
	RuntimeConfig    *runtimeconfig.Store
	Secrets          *secretstore.Store
	Agents           *agents.Store
}

// Open initializes the configured storage backends using the provided context
// and configuration.
// It returns an error if any backend cannot be initialized.
func Open(parent context.Context, cfg Config) (*Stores, error) {
	engine := strings.ToLower(strings.TrimSpace(cfg.Engine))
	var (
		db  *sql.DB
		err error
	)

	switch engine {
	case "sqlite":
		db, err = sqlite.OpenDB(sqlite.Config{DatabasePath: cfg.SQLitePath, BusyTimeout: cfg.StatementTimeout})

	case "postgres":
		db, err = postgres.OpenDB(postgres.Config{
			PostgresURL:      cfg.PostgresURL,
			MaxOpenConns:     cfg.MaxOpenConns,
			MaxIdleConns:     cfg.MaxIdleConns,
			ConnMaxLifetime:  cfg.ConnMaxLifetime,
			ConnectTimeout:   cfg.ConnectTimeout,
			StatementTimeout: cfg.StatementTimeout,

			ConnMaxIdleTime:        cfg.ConnMaxIdleTime,
			LockTimeout:            cfg.LockTimeout,
			IdleTransactionTimeout: cfg.IdleTransactionTimeout,
		})
	default:
		return nil, fmt.Errorf("unsupported database engine %q: expected sqlite or postgres", cfg.Engine)
	}

	if err != nil {
		return nil, err
	}

	fail := func(err error) (*Stores, error) {
		if closeErr := db.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close database after startup failure: %w", closeErr))
		}
		return nil, err
	}

	timeout := cfg.ConnectTimeout
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()

	if err := db.PingContext(ctx); err != nil {
		return fail(fmt.Errorf("connect to %s database: %w", engine, err))
	}

	// Configure SQLite PRAGMAs before running migrations
	if engine == "sqlite" {
		if err := sqlite.Configure(ctx, db); err != nil {
			return fail(err)
		}
	}

	// Run embedded migrations. They get their own deadline: a migration that
	// rebuilds a table (a constraint change on SQLite) is proportional to the data and can
	// take far longer than connecting, and failing it would stop the upgrade.
	migrationTimeout := cfg.MigrationTimeout
	if migrationTimeout <= 0 {
		migrationTimeout = 10 * time.Minute
	}
	migrationCtx, cancelMigrations := context.WithTimeout(parent, migrationTimeout)
	defer cancelMigrations()
	migrator := NewMigrator(db, engine, cfg.logger("store-migrations"))
	if err := migrator.Up(migrationCtx); err != nil {
		return fail(fmt.Errorf("migrate %s database: %w", engine, err))
	}

	// Secure file permissions post-migration/creation for SQLite
	if engine == "sqlite" {
		if err := sqlite.SecureFile(cfg.SQLitePath); err != nil {
			return fail(err)
		}
	}

	// Assemble the Store container
	stores := &Stores{
		DB:     db,
		engine: engine,
	}

	dialect := sqldialect.SQLite
	if engine == EnginePostgres {
		dialect = sqldialect.PostgreSQL
	}
	accountStore, err := accounts.New(db, dialect, cfg.logger("store-accounts"))
	if err != nil {
		return fail(err)
	}
	keys := cfg.Keys
	if keys == nil {
		local, err := secrets.NewLocalProvider("", cfg.EncryptionSecret, nil)
		if err != nil {
			return fail(fmt.Errorf("initialize key provider: %w", err))
		}
		keys = local
	}
	stores.Keys = keys
	cipher, err := resources.NewDataCipher(keys)
	if err != nil {
		return fail(err)
	}
	accountStore.SealWith(cipher)
	resourceStore, err := resources.New(db, dialect, cipher, cfg.logger("store-resources"), accountStore.AppendAudit)
	if err != nil {
		return fail(fmt.Errorf("initialize managed resource repositories: %w", err))
	}
	warnUnsealedData(migrationCtx, resourceStore, cfg.logger("store-resources"))
	stores.Users, stores.Access, stores.Environments, stores.Audit = accountStore, accountStore, accountStore, accountStore
	stores.Invitations, stores.AuthzDenials, stores.AuditAnchors = accountStore, accountStore, accountStore
	stores.Sessions, stores.LoginThrottle, stores.SecondFactors = accountStore, accountStore, accountStore
	stores.TokenRejections, stores.MemberGrants = accountStore, accountStore
	stores.ResourceHosts, stores.ResourceProfiles, stores.Operations = resourceStore, resourceStore, resourceStore
	stores.Outbox, stores.ResourceLeases = resourceStore, resourceStore
	if stores.Agents, err = agents.New(db, dialect, accountStore.AppendAudit, cfg.logger("store-agents")); err != nil {
		return fail(err)
	}
	if stores.RuntimeConfig, err = runtimeconfig.New(db, dialect, cfg.logger("store-runtimeconfig"), accountStore.AppendAudit); err != nil {
		return fail(fmt.Errorf("initialize runtime configuration repository: %w", err))
	}
	if stores.Secrets, err = secretstore.New(db, dialect, cfg.logger("store-secrets"), accountStore.AppendAudit); err != nil {
		return fail(fmt.Errorf("initialize Secret Store repository: %w", err))
	}

	return stores, nil
}

// warnUnsealedData reports stored Operation data that can no longer be read.
// It does not stop startup: only the rows concerned are affected.
func warnUnsealedData(ctx context.Context, resourceStore *resources.Store, logger *slog.Logger) {
	count, err := resourceStore.CountUnsealedOperationData(ctx)
	switch {
	case err != nil:
		logger.Warn("could not check for unsealed Operation data", "error", err)
	case count > 0:
		logger.Warn("stored Operation data is not sealed and cannot be read; see the key management guide", "values", count)
	}
}

// Close releases the resources held by all configured storage backends.
// It returns an error if any backend fails to close.
func (s *Stores) Close() error {
	if s == nil || s.DB == nil {
		return nil
	}
	return s.DB.Close()
}

// Engine reports the configured database profile used for capability wiring.
func (s *Stores) Engine() string {
	if s == nil {
		return ""
	}
	return s.engine
}

// Ping verifies connectivity to all configured storage backends.
// It returns an error if any backend is unreachable.
func (s *Stores) Ping(ctx context.Context) error {
	if s == nil || s.DB == nil {
		return errors.New("database is not initialized")
	}
	if ctx == nil {
		return errors.New("database ping context is required")
	}
	if err := s.DB.PingContext(ctx); err != nil {
		return fmt.Errorf("ping %s database: %w", s.engine, err)
	}
	return nil
}

// CheckReadiness reports whether all configured storage backends are ready.
// It returns an error if any backend is unavailable.
func (s *Stores) CheckReadiness(ctx context.Context) error { return s.Ping(ctx) }

// DatabaseStats returns connection pool statistics for the configured database.
func (s *Stores) DatabaseStats() sql.DBStats {
	if s == nil || s.DB == nil {
		return sql.DBStats{}
	}
	return s.DB.Stats()
}
