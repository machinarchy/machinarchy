// Package configs persists configurations, plans, rollouts, policies and workflows with their runs.
package configs

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	opstore "github.com/machinarchy/machinarchy/internal/store/resources/operations"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// ConfigStore persists the config resources.
type ConfigStore struct {
	core    *core.Core
	db      *sql.DB
	dialect sqldialect.Dialect
	cipher  *core.DataCipher
	logger  *slog.Logger
	ops     *opstore.OperationStore
}

// Store is the receiver the files of this package use.
type Store = ConfigStore

// New creates the store over the shared core.
func New(c *core.Core, ops *opstore.OperationStore) *ConfigStore {
	return &ConfigStore{core: c, db: c.DB, dialect: c.Dialect, cipher: c.Cipher, logger: c.Logger, ops: ops}
}

func (s *Store) bind(query string) string { return s.dialect.Bind(query) }

func (s *Store) inTx(ctx context.Context, what string, write func(context.Context, *sql.Tx) error) error {
	return s.core.InTx(ctx, what, write)
}

func (s *Store) insertConfigPolicyDecision(ctx context.Context, tx *sql.Tx, decision *resource.ConfigPolicyDecision) error {
	return s.core.InsertConfigPolicyDecision(ctx, tx, decision)
}

func (s *Store) audit(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, action, targetType string,
	targetID string, details map[string]string) error {
	return s.core.Audit(ctx, tx, workspaceID, action, targetType, targetID, details)
}

type rowScanner = core.RowScanner
type rowsQueryer = core.RowsQueryer

var (
	encodeJSON = core.EncodeJSON
	decodeJSON = core.DecodeJSON
	dataAAD    = core.DataAAD
)

const (
	columnWorkflow      = core.ColumnWorkflow
	columnConfiguration = core.ColumnConfiguration
	columnCatalog       = core.ColumnCatalog
)
