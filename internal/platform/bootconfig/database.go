package bootconfig

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// DatabaseEngine represents the type of database engine used (e.g., SQLite, Postgres).
type DatabaseEngine string

// Validate checks if the DatabaseEngine value is valid (either SQLite or Postgres).
func (de DatabaseEngine) Validate() error {
	switch de {
	case SQLite, Postgres:
		return nil
	default:
		return fmt.Errorf("MACHINARCHY_DATABASE_ENGINE must be 'sqlite' or 'postgres' (got: %q)", de)
	}
}

// DatabaseConfig holds the configuration for the database connection.
type DatabaseConfig struct {
	Engine          DatabaseEngine
	Path            string
	URL             string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	ConnectTimeout  time.Duration
	// ConnMaxIdleTime closes a connection that nobody used for that long.
	ConnMaxIdleTime time.Duration
	// MigrationTimeout bounds schema migrations at startup. A migration that
	// rewrites a table takes time proportional to the data.
	MigrationTimeout time.Duration
}

// Database defaults.
const (
	DefaultDatabasePath             = "./data/machinarchy.db"
	DefaultDatabaseConnectTimeout   = 5 * time.Second
	DefaultDatabaseMigrationTimeout = 10 * time.Minute
	// DatabaseIdleTransactionTimeout ends a PostgreSQL transaction in which
	// nothing happens. Ours do nothing but talk to the database.
	DatabaseIdleTransactionTimeout = time.Minute
)

// WithDefaults fills unset fields: the engine, the SQLite path and the
// timeouts. The pool sizes depend on the engine and are set by loadDatabase.
func (d DatabaseConfig) WithDefaults() DatabaseConfig {
	if d.Engine == "" {
		d.Engine = SQLite
	}
	if d.Path == "" {
		d.Path = DefaultDatabasePath
	}
	if d.ConnectTimeout == 0 {
		d.ConnectTimeout = DefaultDatabaseConnectTimeout
	}
	if d.MigrationTimeout == 0 {
		d.MigrationTimeout = DefaultDatabaseMigrationTimeout
	}
	return d
}

// loadDatabaseTarget reads the engine and its target (path or URL). Validate
// checks the values.
func loadDatabaseTarget(get func(string, ...string) string) (DatabaseConfig, error) {
	target, err := secretSetting(get, "MACHINARCHY_DATABASE_URL")
	if err != nil {
		return DatabaseConfig{}, err
	}
	return DatabaseConfig{
		Engine: DatabaseEngine(strings.ToLower(get("MACHINARCHY_DATABASE_ENGINE", string(SQLite)))),
		Path:   get("MACHINARCHY_DATABASE_PATH", DefaultDatabasePath),
		URL:    target,
	}.WithDefaults(), nil
}

// loadTuning reads the connection pool and timeout settings, whose defaults
// depend on the engine.
func (d DatabaseConfig) loadTuning(get func(string, ...string) string) (DatabaseConfig, error) {
	defaultOpen, defaultIdle := 1, 1
	lifetimeDefault, idleTimeDefault := "0s", "0s" // SQLite default blocks connection drops to keep memory spaces isolated

	if d.Engine == Postgres {
		defaultOpen, defaultIdle = 20, 5
		lifetimeDefault, idleTimeDefault = "30m", "5m"
	}

	maxOpen, err := parseNumericBounds(get("MACHINARCHY_DATABASE_MAX_OPEN_CONNS", strconv.Itoa(defaultOpen)), "MACHINARCHY_DATABASE_MAX_OPEN_CONNS", 1, false)
	if err != nil {
		return d, err
	}

	maxIdle, err := parseNumericBounds(get("MACHINARCHY_DATABASE_MAX_IDLE_CONNS", strconv.Itoa(defaultIdle)), "MACHINARCHY_DATABASE_MAX_IDLE_CONNS", 0, true)
	if err != nil {
		return d, err
	}

	lifetime, err := parseDurationBounds(get("MACHINARCHY_DATABASE_CONN_MAX_LIFETIME", lifetimeDefault), "MACHINARCHY_DATABASE_CONN_MAX_LIFETIME", true)
	if err != nil {
		return d, err
	}

	idleTime, err := parseDurationBounds(get("MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME", idleTimeDefault), "MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME", true)
	if err != nil {
		return d, err
	}

	connectTimeout, err := parseDurationBounds(get("MACHINARCHY_DATABASE_CONNECT_TIMEOUT", d.ConnectTimeout.String()), "MACHINARCHY_DATABASE_CONNECT_TIMEOUT", false)
	if err != nil {
		return d, err
	}
	migrationTimeout, err := parseDurationBounds(get("MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", d.MigrationTimeout.String()), "MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", false)
	if err != nil {
		return d, err
	}
	d.MigrationTimeout = migrationTimeout
	d.MaxOpenConns = maxOpen
	d.MaxIdleConns = maxIdle
	d.ConnMaxLifetime = lifetime
	d.ConnMaxIdleTime = idleTime
	d.ConnectTimeout = connectTimeout
	return d, nil
}

// Validate checks the pool rules and the engine's target. Production
// requires verified TLS to PostgreSQL.
func (d DatabaseConfig) Validate(environment Environment) error {
	// Checked first: with one connection the default number of idle ones is
	// too high as well, and that message would name the wrong setting.
	if d.Engine == Postgres && d.MaxOpenConns < 2 {
		return errors.New("MACHINARCHY_DATABASE_MAX_OPEN_CONNS must be at least 2 for postgres: the migrations at the start hold one connection and use another")
	}
	// Business rule constraint evaluation
	if d.MaxIdleConns > d.MaxOpenConns {
		return errors.New("MACHINARCHY_DATABASE_MAX_IDLE_CONNS must not exceed MACHINARCHY_DATABASE_MAX_OPEN_CONNS")
	}
	if d.Engine == SQLite && (d.MaxOpenConns != 1 || d.MaxIdleConns != 1) {
		return errors.New("sqlite runtime requirements constraint: MAX_OPEN_CONNS and MAX_IDLE_CONNS must equal 1")
	}

	switch d.Engine {
	case SQLite:
		if strings.TrimSpace(d.Path) == "" {
			return errors.New("MACHINARCHY_DATABASE_PATH is required when using sqlite engines")
		}
	case Postgres:
		if strings.TrimSpace(d.URL) == "" {
			return errors.New("MACHINARCHY_DATABASE_URL engine target parameters required when using postgres drivers")
		}
		u, err := url.Parse(d.URL)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
			return errors.New("MACHINARCHY_DATABASE_URL must map out to a valid postgres:// or postgresql:// configuration target")
		}
		if environment == Production && u.Query().Get("sslmode") != "verify-full" {
			return errors.New("MACHINARCHY_DATABASE_URL must set sslmode=verify-full in production")
		}
	default:
		return fmt.Errorf("MACHINARCHY_DATABASE_ENGINE must match values %q or %q", SQLite, Postgres)
	}
	return nil
}

// Supported database engines.
const (
	SQLite   DatabaseEngine = "sqlite"   // SQLite is the default database engine for local development and testing.
	Postgres DatabaseEngine = "postgres" // Postgres is the recommended database engine for production deployments, offering better performance and scalability.
)
