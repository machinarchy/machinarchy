package resources

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqlx"
)

var _ resource.CapabilityRepository = (*Store)(nil)

const agentCommandColumns = `command_id, operation_id, host_id, workspace_id, agent_id, agent_operation_id, type, state,
	attempts, next_attempt_at_ns, created_at_ns, expires_at_ns, result_due_at_ns, published_at_ns, binding_ns`

func scanAgentCommand(row interface{ Scan(...any) error }) (resource.AgentCommand, error) {
	var c resource.AgentCommand
	var operationID, hostID, kind, state string
	var next, created, expires, due, published int64
	if err := row.Scan(&c.CommandID, &operationID, &hostID, &c.WorkspaceID, &c.AgentID, &c.AgentOperationID, &kind, &state,
		&c.Attempts, &next, &created, &expires, &due, &published, &c.BindingEpoch); err != nil {
		return c, err
	}
	c.OperationID, c.HostID = resource.ID(operationID), resource.ID(hostID)
	c.Type, c.State = resource.AgentCommandType(kind), resource.AgentCommandState(state)
	c.NextAttemptAt, c.CreatedAt, c.ExpiresAt = time.Unix(0, next).UTC(), time.Unix(0, created).UTC(), time.Unix(0, expires).UTC()
	if due > 0 {
		c.ResultDueAt = time.Unix(0, due).UTC()
	}
	if published > 0 {
		c.PublishedAt = time.Unix(0, published).UTC()
	}
	return c, nil
}

func (s *Store) insertAgentCommand(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) error {
	var due int64
	if !c.ResultDueAt.IsZero() {
		due = c.ResultDueAt.UnixNano()
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO operation_agent_commands (`+agentCommandColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 0, ?)`),
		c.CommandID, string(c.OperationID), string(c.HostID), c.WorkspaceID, c.AgentID, c.AgentOperationID, string(c.Type),
		string(resource.AgentCommandPending), c.CreatedAt.UnixNano(), c.CreatedAt.UnixNano(), c.ExpiresAt.UnixNano(), due, c.BindingEpoch)
	if err != nil {
		return fmt.Errorf("record agent command: %w", err)
	}
	return nil
}

// DispatchCapabilityTarget implements resource.CapabilityRepository.
func (s *Store) DispatchCapabilityTarget(ctx context.Context, c resource.AgentCommand) error {
	if c.WorkspaceID <= 0 || c.OperationID.Validate() != nil || c.HostID.Validate() != nil || c.CommandID == "" ||
		c.AgentID == "" || c.AgentOperationID == "" || c.Type != resource.AgentCommandRequest || c.ExpiresAt.IsZero() || c.ResultDueAt.IsZero() {
		return fmt.Errorf("%w: a complete request command is required", resource.ErrInvalidResource)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin capability dispatch: %w", err)
	}
	defer sqlx.Rollback(tx, s.logger, "capability dispatch")
	if fence, ok := resource.LeaseFenceFromContext(ctx); ok {
		if err := s.verifyLeaseFence(ctx, tx, fence, c.WorkspaceID, c.OperationID); err != nil {
			return err
		}
	}
	updated, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ?
		WHERE operation_id = ? AND host_id = ? AND state IN (?, ?)
		AND NOT EXISTS (SELECT 1 FROM operation_agent_commands x WHERE x.operation_id = ? AND x.host_id = ? AND x.type = ?)
		AND EXISTS (SELECT 1 FROM operations WHERE id = ? AND workspace_id = ? AND task_name <> ? AND state IN (?, ?))`),
		string(resource.TargetRunning), string(c.OperationID), string(c.HostID), string(resource.TargetPending), string(resource.TargetRunning),
		string(c.OperationID), string(c.HostID), string(resource.AgentCommandRequest),
		string(c.OperationID), c.WorkspaceID, resource.TaskExecRun,
		string(resource.OperationRunning), string(resource.OperationCancelRequested))
	if err != nil {
		return fmt.Errorf("start capability target: %w", err)
	}
	if n, err := updated.RowsAffected(); err != nil {
		return fmt.Errorf("start capability target: %w", err)
	} else if n == 0 {
		return resource.ErrOperationFinished
	}
	if err := s.insertAgentCommand(ctx, tx, c); err != nil {
		return err
	}
	// System-driven progress is not audited (AUDIT/20 F20-05, owner
	// decision): the audit trail records intents and outcomes, and every
	// append serializes on the workspace's chain lock. The state is in the
	// row itself.
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit capability dispatch: %w", err)
	}
	return nil
}

// AddCancelCommands implements resource.CapabilityRepository.
func (s *Store) AddCancelCommands(ctx context.Context, workspaceID int, operationID resource.ID, now time.Time, lifetime time.Duration) (int, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("begin capability cancel: %w", err)
	}
	defer sqlx.Rollback(tx, s.logger, "capability cancel")
	rows, err := tx.QueryContext(ctx, s.bind(`SELECT `+prefixed("c.", agentCommandColumns)+`
		FROM operation_agent_commands c JOIN operation_targets t ON t.operation_id = c.operation_id AND t.host_id = c.host_id
		WHERE c.operation_id = ? AND c.workspace_id = ? AND c.type = ? AND t.state = ?
		AND NOT EXISTS (SELECT 1 FROM operation_agent_commands x WHERE x.operation_id = c.operation_id AND x.host_id = c.host_id AND x.type = ?)`),
		string(operationID), workspaceID, string(resource.AgentCommandRequest), string(resource.TargetRunning), string(resource.AgentCommandCancel))
	if err != nil {
		return 0, fmt.Errorf("list capability targets to cancel: %w", err)
	}
	var requests []resource.AgentCommand
	for rows.Next() {
		c, err := scanAgentCommand(rows)
		if err != nil {
			sqlx.CloseRows(rows, s.logger, "capability cancel")
			return 0, err
		}
		requests = append(requests, c)
	}
	sqlx.CloseRows(rows, s.logger, "capability cancel")
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, request := range requests {
		id, err := NewAgentCommandID()
		if err != nil {
			return 0, err
		}
		if err := s.insertAgentCommand(ctx, tx, resource.AgentCommand{CommandID: id, OperationID: request.OperationID, HostID: request.HostID,
			WorkspaceID: request.WorkspaceID, AgentID: request.AgentID, BindingEpoch: request.BindingEpoch, AgentOperationID: request.AgentOperationID,
			Type: resource.AgentCommandCancel, CreatedAt: now, ExpiresAt: now.Add(lifetime)}); err != nil {
			return 0, err
		}
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit capability cancel: %w", err)
	}
	return len(requests), nil
}

// ListDueAgentCommands implements resource.CapabilityRepository.
func (s *Store) ListDueAgentCommands(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	return s.listAgentCommands(ctx, `SELECT `+agentCommandColumns+` FROM operation_agent_commands
		WHERE state = ? AND next_attempt_at_ns <= ? ORDER BY next_attempt_at_ns, command_id LIMIT ?`,
		string(resource.AgentCommandPending), now.UnixNano(), limit)
}

// ListOverdueCapabilityTargets implements resource.CapabilityRepository.
func (s *Store) ListOverdueCapabilityTargets(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	return s.listAgentCommands(ctx, `SELECT `+prefixed("c.", agentCommandColumns)+`
		FROM operation_agent_commands c JOIN operation_targets t ON t.operation_id = c.operation_id AND t.host_id = c.host_id
		WHERE c.type = ? AND t.state = ? AND c.result_due_at_ns > 0 AND c.result_due_at_ns <= ?
		ORDER BY c.result_due_at_ns LIMIT ?`,
		string(resource.AgentCommandRequest), string(resource.TargetRunning), now.UnixNano(), limit)
}

func (s *Store) listAgentCommands(ctx context.Context, query string, args ...any) ([]resource.AgentCommand, error) {
	if limit, ok := args[len(args)-1].(int); !ok || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("%w: limit must be 1..1000", resource.ErrInvalidResource)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list agent commands: %w", err)
	}
	defer sqlx.CloseRows(rows, s.logger, "list agent commands")
	var commands []resource.AgentCommand
	for rows.Next() {
		c, err := scanAgentCommand(rows)
		if err != nil {
			return nil, fmt.Errorf("scan agent command: %w", err)
		}
		commands = append(commands, c)
	}
	return commands, rows.Err()
}

// MarkAgentCommandPublished implements resource.CapabilityRepository.
func (s *Store) MarkAgentCommandPublished(ctx context.Context, commandID string, now time.Time) error {
	return s.updateAgentCommand(ctx, `UPDATE operation_agent_commands SET state = ?, attempts = attempts + 1, published_at_ns = ?
		WHERE command_id = ? AND state = ?`, string(resource.AgentCommandPublished), now.UnixNano(), commandID, string(resource.AgentCommandPending))
}

// RetryAgentCommand implements resource.CapabilityRepository.
func (s *Store) RetryAgentCommand(ctx context.Context, commandID string, next time.Time) error {
	return s.updateAgentCommand(ctx, `UPDATE operation_agent_commands SET attempts = attempts + 1, next_attempt_at_ns = ?
		WHERE command_id = ? AND state = ?`, next.UnixNano(), commandID, string(resource.AgentCommandPending))
}

// ExpireAgentCommand implements resource.CapabilityRepository.
func (s *Store) ExpireAgentCommand(ctx context.Context, commandID string) error {
	return s.updateAgentCommand(ctx, `UPDATE operation_agent_commands SET state = ? WHERE command_id = ? AND state = ?`,
		string(resource.AgentCommandExpired), commandID, string(resource.AgentCommandPending))
}

func (s *Store) updateAgentCommand(ctx context.Context, query string, args ...any) error {
	updated, err := s.db.ExecContext(ctx, s.bind(query), args...)
	if err != nil {
		return fmt.Errorf("update agent command: %w", err)
	}
	if n, err := updated.RowsAffected(); err != nil {
		return fmt.Errorf("update agent command: %w", err)
	} else if n == 0 {
		return resource.ErrAgentCommandNotFound
	}
	return nil
}

// GetAgentRequest implements resource.CapabilityRepository.
func (s *Store) GetAgentRequest(ctx context.Context, agentOperationID string) (resource.AgentCommand, error) {
	c, err := scanAgentCommand(s.db.QueryRowContext(ctx, s.bind(`SELECT `+agentCommandColumns+` FROM operation_agent_commands
		WHERE agent_operation_id = ? AND type = ?`), agentOperationID, string(resource.AgentCommandRequest)))
	if errors.Is(err, sql.ErrNoRows) {
		return c, resource.ErrAgentCommandNotFound
	}
	if err != nil {
		return c, fmt.Errorf("read agent request: %w", err)
	}
	return c, nil
}

// BindingCurrent implements resource.CapabilityRepository.
func (s *Store) BindingCurrent(ctx context.Context, c resource.AgentCommand) (bool, error) {
	if c.BindingEpoch == 0 {
		return true, nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT 1 FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
		WHERE b.workspace_id = ? AND b.host_id = ? AND b.agent_id = ? AND b.bound_at_ns = ? AND a.revoked_at IS NULL`),
		c.WorkspaceID, string(c.HostID), c.AgentID, c.BindingEpoch).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check host binding: %w", err)
	}
	return true, nil
}

// lockBinding is BindingCurrent inside a result's transaction. The updates
// change nothing: they lock the agent and binding rows, so a rebind or
// revocation either committed before and is seen here, or waits for this
// transaction. The agent row is taken first, as revocation takes it.
func (s *Store) lockBinding(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) (bool, error) {
	if c.BindingEpoch == 0 {
		return true, nil
	}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`UPDATE agents SET revoked_at = revoked_at WHERE id = ? AND revoked_at IS NULL`, []any{c.AgentID}},
		{`UPDATE agent_host_bindings SET bound_at_ns = bound_at_ns
			WHERE workspace_id = ? AND host_id = ? AND agent_id = ? AND bound_at_ns = ?`,
			[]any{c.WorkspaceID, string(c.HostID), c.AgentID, c.BindingEpoch}},
	} {
		updated, err := tx.ExecContext(ctx, s.bind(statement.query), statement.args...)
		if err != nil {
			return false, fmt.Errorf("check host binding: %w", err)
		}
		if n, err := updated.RowsAffected(); err != nil {
			return false, fmt.Errorf("check host binding: %w", err)
		} else if n == 0 {
			return false, nil
		}
	}
	return true, nil
}

// StoreAgentResult implements resource.CapabilityRepository.
func (s *Store) StoreAgentResult(ctx context.Context, c resource.AgentCommand, state resource.TargetState,
	result *resource.TargetResult, facts *resource.HostFacts, packages *resource.HostPackages) (bool, error) {
	if err := validateTargetUpdate(c.WorkspaceID, c.OperationID, c.HostID, state); err != nil {
		return false, err
	}
	var encodedFacts string
	if facts != nil {
		if facts.WorkspaceID != c.WorkspaceID || facts.HostID != c.HostID {
			return false, fmt.Errorf("%w: facts must be for the command's Host", resource.ErrInvalidResource)
		}
		var err error
		if encodedFacts, err = encodeFacts(*facts); err != nil {
			return false, err
		}
	}
	if packages != nil {
		if packages.WorkspaceID != c.WorkspaceID || packages.HostID != c.HostID {
			return false, fmt.Errorf("%w: an inventory must be for the command's Host", resource.ErrInvalidResource)
		}
		if err := packages.Validate(time.Now()); err != nil {
			return false, err
		}
	}
	// Sealing may read the database, so it happens before the transaction.
	result = resource.NormalizeTargetResult(result)
	output, err := s.encryptTargetOutput(ctx, c.WorkspaceID, c.OperationID, c.HostID, result)
	if err != nil {
		return false, fmt.Errorf("encrypt Operation target output: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin agent result: %w", err)
	}
	defer sqlx.Rollback(tx, s.logger, "agent result")
	current, err := s.lockBinding(ctx, tx, c)
	if err != nil {
		return false, err
	}
	if !current {
		state, output = resource.TargetInterrupted, ""
		result = &resource.TargetResult{ErrorClass: resource.ErrorClassStaleAssignment}
	} else {
		if facts != nil {
			if err := s.saveFacts(ctx, tx, *facts, encodedFacts); err != nil {
				return false, err
			}
		}
		if packages != nil {
			if err := s.savePackages(ctx, tx, *packages); err != nil {
				return false, err
			}
		}
	}
	targetErr := s.updateTargetTx(ctx, tx, c.WorkspaceID, c.OperationID, c.HostID, state, result, output)
	if targetErr != nil && !errors.Is(targetErr, resource.ErrOperationFinished) {
		return false, targetErr
	}
	// Facts and the inventory are kept even when the target was already final.
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit agent result: %w", err)
	}
	return !current, targetErr
}

// NewAgentCommandID returns a command ID for the agent protocol.
func NewAgentCommandID() (string, error) { return randomAgentID("cmd-") }

// NewAgentOperationID returns the agent's ID for one target's call.
func NewAgentOperationID() (string, error) { return randomAgentID("op-") }

func randomAgentID(prefix string) (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(raw), nil
}

// prefixed qualifies a comma-separated column list with a table alias.
func prefixed(alias, columns string) string {
	fields := strings.Split(columns, ",")
	for i, field := range fields {
		fields[i] = alias + strings.TrimSpace(field)
	}
	return strings.Join(fields, ", ")
}
