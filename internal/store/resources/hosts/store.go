// Package hosts persists Hosts, their events, access profiles, groups and relationships.
package hosts

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// HostStore persists the host resources.
type HostStore struct {
	core    *core.Core
	db      *sql.DB
	dialect sqldialect.Dialect
	cipher  *core.DataCipher
	logger  *slog.Logger
}

// Store is the receiver the files of this package use.
type Store = HostStore

// New creates the store over the shared core.
func New(c *core.Core) *HostStore {
	return &HostStore{core: c, db: c.DB, dialect: c.Dialect, cipher: c.Cipher, logger: c.Logger}
}

func (s *Store) bind(query string) string { return s.dialect.Bind(query) }

func (s *Store) inTx(ctx context.Context, what string, write func(context.Context, *sql.Tx) error) error {
	return s.core.InTx(ctx, what, write)
}

func (s *Store) audit(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, action, targetType string,
	targetID string, details map[string]string) error {
	return s.core.Audit(ctx, tx, workspaceID, action, targetType, targetID, details)
}

type rowScanner = core.RowScanner
type queryRower = core.QueryRower
type rowsQueryer = core.RowsQueryer

var (
	encodeJSON       = core.EncodeJSON
	decodeJSON       = core.DecodeJSON
	placeholders     = core.Placeholders
	nullableTimeText = core.NullableTimeText
)

func (s *Store) verifyLeaseFence(ctx context.Context, tx *sql.Tx, fence resource.LeaseFence, workspaceID domain.WorkspaceID, id resource.ID) error {
	return s.core.VerifyLeaseFence(ctx, tx, fence, workspaceID, id)
}

var nullablePositiveID = core.NullablePositiveID
