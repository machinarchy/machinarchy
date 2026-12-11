package store

import (
	"context"
	"database/sql"
)

// MigrateUpTo applies the embedded migrations of engine up to and including
// version, leaving the database as an earlier release left it.
func MigrateUpTo(ctx context.Context, db *sql.DB, engine string, version int) error {
	m := NewMigrator(db, engine, nil)
	m.stopAfter = version
	return m.Up(ctx)
}
