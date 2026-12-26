// Package postgres opens PostgreSQL connections and listens for its
// notifications. The queries live in the repository packages under
// internal/store.
package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// Config holds the configuration for connecting to a PostgreSQL database.
type Config struct {
	PostgresURL     string
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	// ConnectTimeout ends every attempt to connect to one address, sign-in
	// included. A connect_timeout in the URL comes first; zero takes 5 s.
	ConnectTimeout time.Duration
	// StatementTimeout, when positive, is set as statement_timeout on every
	// connection (AUDIT Q-20).
	StatementTimeout time.Duration
	// ConnMaxIdleTime, when positive, closes a connection that nobody used
	// for that long.
	ConnMaxIdleTime time.Duration
	// LockTimeout, when positive, ends every wait for a lock (lock_timeout);
	// IdleTransactionTimeout ends the connection of a transaction in which
	// nothing happened for that long (idle_in_transaction_session_timeout). A
	// value for either in the URL comes first.
	LockTimeout            time.Duration
	IdleTransactionTimeout time.Duration
}

const defaultConnectTimeout = 5 * time.Second

// connConfig parses the URL and limits the time to connect. Without a limit a
// server that accepts a connection and never answers holds whoever waits for
// it, unless their context has a deadline.
func (c Config) connConfig() (*pgx.ConnConfig, error) {
	dsn := strings.TrimSpace(c.PostgresURL)
	if dsn == "" {
		return nil, errors.New("PostgreSQL URL is required")
	}
	connConfig, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse PostgreSQL URL: %w", err)
	}
	if connConfig.ConnectTimeout <= 0 {
		connConfig.ConnectTimeout = c.ConnectTimeout
	}
	if connConfig.ConnectTimeout <= 0 {
		connConfig.ConnectTimeout = defaultConnectTimeout
	}
	return connConfig, nil
}

// connector marks a failure to connect with domain.ErrDatabaseUnavailable, so
// that nobody has to guess it from a network error.
type connector struct{ driver.Connector }

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil && !errors.Is(ctx.Err(), context.Canceled) && mayPass(err) {
		return nil, fmt.Errorf("%w: %w", domain.ErrDatabaseUnavailable, err)
	}
	return conn, err
}

// serverConn marks a connection that the other side ended with
// domain.ErrDatabaseConnectionLost: the driver passes such an error on as a bare
// "unexpected EOF". A time limit or our own Close is something else.
type serverConn struct{ net.Conn }

func (c serverConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	return n, lost(err)
}

func (c serverConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	return n, lost(err)
}

func lost(err error) error {
	var network net.Error
	if err == nil || errors.Is(err, net.ErrClosed) || errors.As(err, &network) && network.Timeout() {
		return err
	}
	return fmt.Errorf("%w: %w", domain.ErrDatabaseConnectionLost, err)
}

// mayPass reports whether a later try to connect may work: the server did not
// answer, or it is starting, stopping or full. A refused sign-in or a missing
// database stays until somebody changes the configuration.
func mayPass(err error) bool {
	var refused *pgconn.PgError
	if !errors.As(err, &refused) {
		return true
	}
	switch refused.Code {
	case "57P01", "57P02", "57P03", "53300":
		return true
	}
	return strings.HasPrefix(refused.Code, "08")
}

// OpenDB opens a PostgreSQL database connection using the provided configuration.
func OpenDB(cfg Config) (*sql.DB, error) {
	connConfig, err := cfg.connConfig()
	if err != nil {
		return nil, err
	}
	if cfg.StatementTimeout > 0 {
		// A runtime parameter of the startup message: it holds for every
		// connection the pool opens, unlike a SET on one of them.
		connConfig.RuntimeParams["statement_timeout"] = strconv.FormatInt(cfg.StatementTimeout.Milliseconds(), 10)
	}
	for name, limit := range map[string]time.Duration{"lock_timeout": cfg.LockTimeout, "idle_in_transaction_session_timeout": cfg.IdleTransactionTimeout} {
		if _, chosen := connConfig.RuntimeParams[name]; !chosen && limit > 0 {
			connConfig.RuntimeParams[name] = strconv.FormatInt(limit.Milliseconds(), 10)
		}
	}
	dial := connConfig.DialFunc
	connConfig.DialFunc = func(ctx context.Context, network, address string) (net.Conn, error) {
		conn, err := dial(ctx, network, address)
		if err != nil {
			return nil, err
		}
		return serverConn{conn}, nil
	}
	db := sql.OpenDB(connector{stdlib.GetConnector(*connConfig)})
	maxOpen := cfg.MaxOpenConns
	if maxOpen <= 0 {
		maxOpen = 20
	}
	maxIdle := cfg.MaxIdleConns
	if maxIdle < 0 || maxIdle > maxOpen {
		_ = db.Close()
		return nil, errors.New("PostgreSQL max idle connections must be between 0 and max open connections")
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	if cfg.ConnMaxLifetime > 0 {
		db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	}
	if cfg.ConnMaxIdleTime > 0 {
		db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	}
	return db, nil
}
