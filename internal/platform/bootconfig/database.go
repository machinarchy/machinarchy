package bootconfig

import (
	"errors"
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
		return errors.New("MACHINARCHY_DATABASE_ENGINE must be sqlite or postgres")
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
// timeouts. The pool sizes depend on the engine and are set by loadPool.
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

// loadDatabase reads the engine, its target and the connection settings.
func (c *Config) loadDatabase(get getter) error {
	var wrong Mistakes
	target, targetErr := secretSetting(get, "MACHINARCHY_DATABASE_URL")
	wrong.add(targetErr)
	d := DatabaseConfig{
		Engine: DatabaseEngine(strings.ToLower(get("MACHINARCHY_DATABASE_ENGINE", string(SQLite)))),
		Path:   get("MACHINARCHY_DATABASE_PATH", DefaultDatabasePath),
		URL:    target,
	}.WithDefaults()
	engineErr := d.Engine.Validate()
	wrong.add(engineErr)
	poolErr := d.loadPool(get)
	wrong.add(poolErr)
	wrong.add(d.loadTimeouts(get))
	// The rules for the pool and the target are the engine's, and hold for
	// values that could be read.
	if engineErr == nil && poolErr == nil {
		wrong.add(d.validatePool())
	}
	if engineErr == nil && targetErr == nil {
		wrong.add(d.validateTarget(c.Environment))
	}
	c.Database = d
	return wrong.err()
}

// loadPool reads the size of the connection pool, whose defaults depend on the
// engine.
func (d *DatabaseConfig) loadPool(get getter) error {
	defaultOpen, defaultIdle := 1, 1
	if d.Engine == Postgres {
		defaultOpen, defaultIdle = 20, 5
	}
	var wrong Mistakes
	var err error
	d.MaxOpenConns, err = parseAtLeast(get("MACHINARCHY_DATABASE_MAX_OPEN_CONNS", strconv.Itoa(defaultOpen)), "MACHINARCHY_DATABASE_MAX_OPEN_CONNS", 1)
	wrong.add(err)
	d.MaxIdleConns, err = parseAtLeast(get("MACHINARCHY_DATABASE_MAX_IDLE_CONNS", strconv.Itoa(defaultIdle)), "MACHINARCHY_DATABASE_MAX_IDLE_CONNS", 0)
	wrong.add(err)
	return wrong.err()
}

// loadTimeouts reads how long connections live and how long the start waits.
func (d *DatabaseConfig) loadTimeouts(get getter) error {
	// SQLite keeps its one connection.
	lifetimeDefault, idleTimeDefault := "0s", "0s"
	if d.Engine == Postgres {
		lifetimeDefault, idleTimeDefault = "30m", "5m"
	}
	var wrong Mistakes
	for _, setting := range []struct {
		name, fallback string
		allowZero      bool
		into           *time.Duration
	}{
		{"MACHINARCHY_DATABASE_CONN_MAX_LIFETIME", lifetimeDefault, true, &d.ConnMaxLifetime},
		{"MACHINARCHY_DATABASE_CONN_MAX_IDLE_TIME", idleTimeDefault, true, &d.ConnMaxIdleTime},
		{"MACHINARCHY_DATABASE_CONNECT_TIMEOUT", d.ConnectTimeout.String(), false, &d.ConnectTimeout},
		{"MACHINARCHY_DATABASE_MIGRATION_TIMEOUT", d.MigrationTimeout.String(), false, &d.MigrationTimeout},
	} {
		value, err := parseDurationBounds(get(setting.name, setting.fallback), setting.name, setting.allowZero)
		wrong.add(err)
		*setting.into = value
	}
	return wrong.err()
}

// Validate checks the pool rules and the engine's target. Production
// requires verified TLS to PostgreSQL.
func (d DatabaseConfig) Validate(environment Environment) error {
	if err := d.Engine.Validate(); err != nil {
		return err
	}
	var wrong Mistakes
	wrong.add(d.validatePool())
	wrong.add(d.validateTarget(environment))
	return wrong.err()
}

func (d DatabaseConfig) validatePool() error {
	switch {
	case d.Engine == SQLite && (d.MaxOpenConns != 1 || d.MaxIdleConns != 1):
		return errors.New("MACHINARCHY_DATABASE_MAX_OPEN_CONNS and MACHINARCHY_DATABASE_MAX_IDLE_CONNS must equal 1 with sqlite")
	// Before the number of idle ones: with one connection their default is too
	// high as well, and that message would name the wrong setting.
	case d.Engine == Postgres && d.MaxOpenConns < 2:
		return errors.New("MACHINARCHY_DATABASE_MAX_OPEN_CONNS must be at least 2 for postgres: the migrations at the start hold one connection and use another")
	case d.MaxIdleConns > d.MaxOpenConns:
		return errors.New("MACHINARCHY_DATABASE_MAX_IDLE_CONNS must not exceed MACHINARCHY_DATABASE_MAX_OPEN_CONNS")
	}
	return nil
}

func (d DatabaseConfig) validateTarget(environment Environment) error {
	if d.Engine == SQLite {
		if strings.TrimSpace(d.Path) == "" {
			return errors.New("MACHINARCHY_DATABASE_PATH is required with sqlite")
		}
		return nil
	}
	if strings.TrimSpace(d.URL) == "" {
		return errors.New("MACHINARCHY_DATABASE_URL or MACHINARCHY_DATABASE_URL_FILE is required with postgres")
	}
	u, err := url.Parse(d.URL)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
		return errors.New("MACHINARCHY_DATABASE_URL must be a valid postgres:// or postgresql:// address")
	}
	if environment == Production && u.Query().Get("sslmode") != "verify-full" {
		return errors.New("MACHINARCHY_DATABASE_URL must set sslmode=verify-full in production")
	}
	return nil
}

// Supported database engines.
const (
	SQLite   DatabaseEngine = "sqlite"   // SQLite is the default database engine for local development and testing.
	Postgres DatabaseEngine = "postgres" // Postgres is the recommended database engine for production deployments, offering better performance and scalability.
)
