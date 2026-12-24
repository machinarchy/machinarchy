package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// DefaultRunOutputRetention names the age after which a new database clears run
// output when no setting says otherwise.
const DefaultRunOutputRetention = "run_output_retention"

// DatabaseDefault returns a default the database got when it was created, or ""
// when it has none, as one from before that default does.
func (s *Stores) DatabaseDefault(ctx context.Context, name string) (string, error) {
	dialect := sqldialect.SQLite
	if s.engine == EnginePostgres {
		dialect = sqldialect.PostgreSQL
	}
	var value string
	err := s.DB.QueryRowContext(ctx, dialect.Bind(`SELECT value FROM database_defaults WHERE name = ?`), name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read database default %s: %w", name, err)
	}
	return value, nil
}
