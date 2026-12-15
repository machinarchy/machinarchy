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
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// AuditAppender writes an audit event inside a transaction.
type AuditAppender func(context.Context, *sql.Tx, domain.AuditEvent) error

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
	return &Core{DB: db, Dialect: dialect, Cipher: cipher, AppendAudit: appendAudit, Logger: logger}, nil
}

// Bind adapts placeholders to the dialect.
func (c *Core) Bind(query string) string { return c.Dialect.Bind(query) }

// Audit appends an audit event in tx.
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

// InTx runs write in one transaction.
func (c *Core) InTx(ctx context.Context, what string, write func(*sql.Tx) error) error {
	tx, err := c.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s: %w", what, err)
	}
	defer sqldialect.Rollback(tx, c.Logger, what)
	if err := write(tx); err != nil {
		return err
	}
	return tx.Commit()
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
