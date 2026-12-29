// Package operations persists Operations, agent commands, facts, packages, schedules, the outbox and leases.
package operations

import (
	"context"
	"database/sql"
	"log/slog"
	"sync/atomic"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// OperationStore persists the Operation resources.
type OperationStore struct {
	core        *core.Core
	db          *sql.DB
	dialect     sqldialect.Dialect
	cipher      *core.DataCipher
	logger      *slog.Logger
	appendAudit core.AuditAppender
	// onAgentQueued is told about commands this process queued (ADR-082).
	onAgentQueued atomic.Pointer[func(string)]
}

// Store is the receiver the files of this package use.
type Store = OperationStore

// New creates the store over the shared core.
func New(c *core.Core) *OperationStore {
	return &OperationStore{core: c, db: c.DB, dialect: c.Dialect, cipher: c.Cipher, logger: c.Logger, appendAudit: c.AppendAudit}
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

var (
	encodeJSON       = core.EncodeJSON
	decodeJSON       = core.DecodeJSON
	placeholders     = core.Placeholders
	nullableTimeText = core.NullableTimeText
	dataAAD          = core.DataAAD
	wipe             = core.Wipe
	keyPrefixes      = core.KeyPrefixes
)

const (
	columnSpec        = core.ColumnSpec
	columnOutput      = core.ColumnOutput
	columnLive        = core.ColumnLive
	columnRequest     = core.ColumnRequest
	columnSchedule    = core.ColumnSchedule
	columnWorkflow    = core.ColumnWorkflow
	columnRunTemplate = core.ColumnRunTemplate

	columnSecondFactor      = core.ColumnSecondFactor
	columnSecondFactorSetup = core.ColumnSecondFactorSetup

	sealedPrefix = core.SealedPrefix
)

func (s *Store) verifyLeaseFence(ctx context.Context, tx *sql.Tx, fence resource.LeaseFence, workspaceID domain.WorkspaceID, id resource.ID) error {
	return s.core.VerifyLeaseFence(ctx, tx, fence, workspaceID, id)
}
