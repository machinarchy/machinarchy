package store

import (
	"context"
	"database/sql"
	"time"
)

// MigrateUpTo applies the embedded migrations of engine up to and including
// version, leaving the database as an earlier release left it.
func MigrateUpTo(ctx context.Context, db *sql.DB, engine string, version int) error {
	m := NewMigrator(db, engine, nil)
	m.stopAfter = version
	return m.Up(ctx)
}

// MigrateWithLockWait applies every migration of engine; each waits at most
// wait for a lock.
func MigrateWithLockWait(ctx context.Context, db *sql.DB, engine string, wait time.Duration) error {
	m := NewMigrator(db, engine, nil)
	m.lockWait = wait
	return m.Up(ctx)
}
