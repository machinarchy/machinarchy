// Package resources implements the persistence shared by the SQLite and
// PostgreSQL adapters for canonical managed resources. Engine-specific SQL
// placeholders are selected by the adapter at construction time; lifecycle
// rules remain in internal/domain/resource.
package resources

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

type auditAppender func(context.Context, *sql.Tx, domain.AuditEvent) error

type Store struct {
	db          *sql.DB
	dialect     sqldialect.Dialect
	cipher      *DataCipher
	appendAudit auditAppender
	logger      *slog.Logger
	// onAgentQueued is told about commands this process queued (ADR-082).
	onAgentQueued atomic.Pointer[func(string)]
}

func New(db *sql.DB, dialect sqldialect.Dialect, cipher *DataCipher, logger *slog.Logger,
	appendAuditFn func(context.Context, *sql.Tx, domain.AuditEvent) error) (*Store, error) {
	if db == nil || !dialect.Valid() || cipher == nil || appendAuditFn == nil {
		return nil, errors.New("resource store requires a database, supported dialect, Operation data cipher, and audit appender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, dialect: dialect, cipher: cipher, appendAudit: appendAuditFn, logger: logger}, nil
}

func (s *Store) bind(query string) string { return s.dialect.Bind(query) }

func encodeJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode resource data: %w", err)
	}
	return string(data), nil
}

func decodeJSON(text string, value any) error {
	if err := json.Unmarshal([]byte(text), value); err != nil {
		return fmt.Errorf("decode resource data: %w", err)
	}
	return nil
}

func (s *Store) audit(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, action, targetType string,
	targetID string, details map[string]string) error {
	return s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: action,
		TargetType: targetType, TargetID: targetID, Details: details})
}

type queryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

type rowScanner interface{ Scan(...any) error }

func nullableTimeText(value *time.Time) any {
	if value == nil {
		return nil
	}
	return sqldialect.Time(*value)
}

func placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}
