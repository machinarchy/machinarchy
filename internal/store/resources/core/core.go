// Package core holds what the resource store packages share: the database
// handle, the Operation data cipher, audit appending and small SQL helpers.
package core

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// AuditAppender writes an audit event inside a transaction.
type AuditAppender = txn.AuditAppender

// Core is the shared state of the resource stores.
type Core struct {
	DB          *sql.DB
	Dialect     sqldialect.Dialect
	Cipher      *DataCipher
	AppendAudit AuditAppender
	Logger      *slog.Logger
}

// New creates a Core.
func New(db *sql.DB, dialect sqldialect.Dialect, cipher *DataCipher, logger *slog.Logger, appendAudit AuditAppender) (*Core, error) {
	if db == nil || !dialect.Valid() || cipher == nil || appendAudit == nil {
		return nil, errors.New("resource store requires a database, supported dialect, Operation data cipher, and audit appender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Core{DB: db, Dialect: dialect, Cipher: cipher, AppendAudit: txn.AuditLast(appendAudit), Logger: logger}, nil
}

// Bind adapts placeholders to the dialect.
func (c *Core) Bind(query string) string { return c.Dialect.Bind(query) }

// Audit appends an audit event in tx, after everything else InTx writes.
func (c *Core) Audit(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, action, targetType string,
	targetID string, details map[string]string) error {
	return c.AppendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: action,
		TargetType: targetType, TargetID: targetID, Details: details})
}

// EncodeJSON renders a stored value.
func EncodeJSON(value any) (string, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("encode resource data: %w", err)
	}
	return string(data), nil
}

// DecodeJSON parses a stored value.
func DecodeJSON(text string, value any) error {
	if err := json.Unmarshal([]byte(text), value); err != nil {
		return fmt.Errorf("decode resource data: %w", err)
	}
	return nil
}

// QueryRower is the part of *sql.DB and *sql.Tx that reads one row.
type QueryRower interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// RowScanner is *sql.Row or *sql.Rows.
type RowScanner interface{ Scan(...any) error }

// NullableTimeText renders an optional time for a text column.
func NullableTimeText(value *time.Time) any {
	if value == nil {
		return nil
	}
	return sqldialect.Time(*value)
}

// Placeholders renders n comma-separated placeholders.
func Placeholders(n int) string {
	return strings.TrimSuffix(strings.Repeat("?,", n), ",")
}

type RowsQueryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// Reader is the transaction that ctx is part of (InTx), or else the database.
// A read that a larger write may need, such as an import, goes through it: a
// read over the database would wait forever on SQLite, which has one connection,
// and would not see what the write has done so far.
func (c *Core) Reader(ctx context.Context) txn.Queryer { return txn.Reader(ctx, c.DB) }

// InTx runs write in one transaction, again after a deadlock (txn.Run). Rows
// are locked in one order: what owns the work (a schedule, an assignment, a
// rollout, an enrollment token), Hosts by ID, Access Profiles by ID, the lease
// or agent, and then what hangs on a Host. The audit chain comes last.
func (c *Core) InTx(ctx context.Context, what string, write func(context.Context, *sql.Tx) error) error {
	return txn.Run(ctx, c.DB, c.Logger, what, write)
}

// KeepHosts keeps the Hosts from being deleted until tx ends. Whoever writes
// what hangs on a Host takes this first: a deletion holds the Host and then
// takes everything below it.
func (c *Core) KeepHosts(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, ids ...resource.ID) error {
	return c.LockRows(ctx, tx, "managed_hosts", "KEY SHARE", workspaceID, ids...)
}

// lockBatch keeps one lock statement well below the parameter limit.
const lockBatch = 500

// LockRows locks the rows of table with the given IDs in ID order, so that two
// transactions that lock several of them cannot wait for each other. A missing
// row is left to the caller. SQLite has one writer and needs no locks.
func (c *Core) LockRows(ctx context.Context, tx *sql.Tx, table, strength string, workspaceID domain.WorkspaceID, ids ...resource.ID) error {
	if c.Dialect != sqldialect.PostgreSQL {
		return nil
	}
	ids = slices.Clone(ids)
	slices.Sort(ids)
	for batch := range slices.Chunk(slices.Compact(ids), lockBatch) {
		args := []any{workspaceID}
		for _, id := range batch {
			args = append(args, string(id))
		}
		// #nosec G202 -- table and strength are constants of the callers; values are bound.
		if _, err := tx.ExecContext(ctx, c.Bind(`SELECT id FROM `+table+` WHERE workspace_id=? AND id IN (`+Placeholders(len(batch))+`) ORDER BY id FOR `+strength),
			args...); err != nil {
			return fmt.Errorf("lock %s: %w", table, err)
		}
	}
	return nil
}

// InsertConfigPolicyDecision stores a decision unless an identical one is kept,
// audits a new one that blocks and drops the assignment's oldest beyond
// MaxConfigPolicyDecisions. A nil decision stores nothing.
func (c *Core) InsertConfigPolicyDecision(ctx context.Context, tx *sql.Tx, decision *resource.ConfigPolicyDecision) error {
	if decision == nil {
		return nil
	}
	if decision.ID.Validate() != nil || decision.AssignmentID.Validate() != nil || decision.WorkspaceID <= 0 {
		return fmt.Errorf("%w: invalid config policy decision", resource.ErrInvalidResource)
	}
	digest, err := decision.Digest()
	if err != nil {
		return err
	}
	body, err := EncodeJSON(decision)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, c.Bind(`INSERT INTO config_policy_decisions(id,workspace_id,assignment_id,digest,body,created_at)
		VALUES(?,?,?,?,?,?) ON CONFLICT (workspace_id,assignment_id,digest) DO NOTHING`),
		string(decision.ID), decision.WorkspaceID, string(decision.AssignmentID), digest, body, sqldialect.Time(decision.DecidedAt))
	if err != nil {
		return fmt.Errorf("insert config policy decision: %w", err)
	}
	inserted, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("insert config policy decision: %w", err)
	}
	if inserted == 0 {
		return nil
	}
	if _, err := tx.ExecContext(ctx, c.Bind(`DELETE FROM config_policy_decisions WHERE workspace_id=? AND assignment_id=? AND id NOT IN (
		SELECT id FROM config_policy_decisions WHERE workspace_id=? AND assignment_id=? ORDER BY created_at DESC, id DESC LIMIT ?)`),
		decision.WorkspaceID, string(decision.AssignmentID), decision.WorkspaceID, string(decision.AssignmentID), resource.MaxConfigPolicyDecisions); err != nil {
		return fmt.Errorf("prune config policy decisions: %w", err)
	}
	if decision.Outcome != resource.ConfigPolicyBlocked {
		return nil
	}
	details := map[string]string{"decision_id": string(decision.ID), "path": decision.Path,
		"hosts": strconv.Itoa(len(decision.Hosts)), "blocked_hosts": strconv.Itoa(decision.BlockedHosts()), "rules": decision.BrokenRules()}
	if decision.PlanID != "" {
		details["plan_id"] = string(decision.PlanID)
	}
	return c.Audit(ctx, tx, decision.WorkspaceID, domain.AuditConfigPolicyBlocked, domain.AuditTargetAssignment, string(decision.AssignmentID), details)
}
