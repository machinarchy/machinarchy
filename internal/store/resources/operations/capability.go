package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

const agentCommandColumns = `command_id, operation_id, host_id, workspace_id, agent_id, agent_operation_id, type, state,
	attempts, next_attempt_at_ns, created_at_ns, expires_at_ns, result_due_at_ns, published_at_ns, binding_ns, sends, sent_at_ns`

func scanAgentCommand(row interface{ Scan(...any) error }) (resource.AgentCommand, error) {
	var c resource.AgentCommand
	var operationID, hostID, kind, state string
	var next, created, expires, due, published, sent int64
	if err := row.Scan(&c.CommandID, &operationID, &hostID, &c.WorkspaceID, &c.AgentID, &c.AgentOperationID, &kind, &state,
		&c.Attempts, &next, &created, &expires, &due, &published, &c.BindingEpoch, &c.Sends, &sent); err != nil {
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
	if sent > 0 {
		c.SentAt = time.Unix(0, sent).UTC()
	}
	return c, nil
}

func (s *Store) insertAgentCommand(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) error {
	var due int64
	if !c.ResultDueAt.IsZero() {
		due = c.ResultDueAt.UnixNano()
	}
	// Due at once unless the caller says otherwise.
	next := c.NextAttemptAt
	if next.IsZero() {
		next = c.CreatedAt
	}
	_, err := tx.ExecContext(ctx, s.bind(`INSERT INTO operation_agent_commands (`+agentCommandColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, ?, ?, ?, ?, 0, ?, 0, 0)`),
		c.CommandID, string(c.OperationID), string(c.HostID), c.WorkspaceID, c.AgentID, c.AgentOperationID, string(c.Type),
		string(resource.AgentCommandPending), next.UnixNano(), c.CreatedAt.UnixNano(), c.ExpiresAt.UnixNano(), due, c.BindingEpoch)
	if err != nil {
		return fmt.Errorf("record agent command: %w", err)
	}
	return s.notifyAgentQueued(ctx, tx, c.AgentID)
}

// DispatchCapabilityTarget implements resource.CapabilityRepository.
func (s *Store) DispatchCapabilityTarget(ctx context.Context, c resource.AgentCommand) error {
	if c.WorkspaceID <= 0 || c.OperationID.Validate() != nil || c.HostID.Validate() != nil || c.CommandID == "" ||
		c.AgentID == "" || c.AgentOperationID == "" || c.Type != resource.AgentCommandRequest || c.ExpiresAt.IsZero() || c.ResultDueAt.IsZero() {
		return fmt.Errorf("%w: a complete request command is required", resource.ErrInvalidResource)
	}
	if err := s.inTx(ctx, "capability dispatch", func(ctx context.Context, tx *sql.Tx) error {
		if fence, ok := resource.LeaseFenceFromContext(ctx); ok {
			if err := s.verifyLeaseFence(ctx, tx, fence, c.WorkspaceID, c.OperationID); err != nil {
				return err
			}
		}
		// Only a Pending target is taken, so of two replicas one wins. It holds no
		// lease: the stored command reports its outcome.
		updated, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ?, dispatch_attempt = 1, dispatch_owner = '', dispatch_lease_ns = 0
		WHERE operation_id = ? AND host_id = ? AND state = ?
		AND EXISTS (SELECT 1 FROM operations WHERE id = ? AND workspace_id = ? AND task_name <> ? AND state = ?)`),
			string(resource.TargetRunning), string(c.OperationID), string(c.HostID), string(resource.TargetPending),
			string(c.OperationID), c.WorkspaceID, resource.TaskExecRun, string(resource.OperationRunning))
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
		return nil
	}); err != nil {
		return err
	}
	s.agentQueued(c.AgentID)
	return nil
}

// AddCancelCommands implements resource.CapabilityRepository.
func (s *Store) AddCancelCommands(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID, now time.Time, lifetime time.Duration) (int, error) {
	requests, err := txn.Value(ctx, s.db, s.logger, "capability cancel", func(ctx context.Context, tx *sql.Tx) ([]resource.AgentCommand, error) {
		//nolint:sqlclosecheck // closed before the inserts below use the transaction
		rows, err := tx.QueryContext(ctx, s.bind(`SELECT `+prefixed("c.", agentCommandColumns)+`
		FROM operation_agent_commands c JOIN operation_targets t ON t.operation_id = c.operation_id AND t.host_id = c.host_id
		WHERE c.operation_id = ? AND c.workspace_id = ? AND c.type = ? AND t.state = ?
		AND NOT EXISTS (SELECT 1 FROM operation_agent_commands x WHERE x.operation_id = c.operation_id AND x.host_id = c.host_id AND x.type = ?)`),
			string(operationID), workspaceID, string(resource.AgentCommandRequest), string(resource.TargetRunning), string(resource.AgentCommandCancel))
		if err != nil {
			return nil, fmt.Errorf("list capability targets to cancel: %w", err)
		}
		var requests []resource.AgentCommand
		for rows.Next() {
			c, err := scanAgentCommand(rows)
			if err != nil {
				sqldialect.CloseRows(rows, s.logger, "capability cancel")
				return nil, err
			}
			requests = append(requests, c)
		}
		sqldialect.CloseRows(rows, s.logger, "capability cancel")
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for _, request := range requests {
			id, err := resource.NewAgentCommandID()
			if err != nil {
				return nil, err
			}
			// Its lifetime counts from its creation, so it does not expire before
			// its request when this clock runs behind.
			created := after(now, request.CreatedAt)
			if err := s.insertAgentCommand(ctx, tx, resource.AgentCommand{CommandID: id, OperationID: request.OperationID, HostID: request.HostID,
				WorkspaceID: request.WorkspaceID, AgentID: request.AgentID, BindingEpoch: request.BindingEpoch, AgentOperationID: request.AgentOperationID,
				Type: resource.AgentCommandCancel, CreatedAt: created, NextAttemptAt: now, ExpiresAt: created.Add(lifetime)}); err != nil {
				return nil, err
			}
		}
		return requests, nil
	})
	if err != nil {
		return 0, err
	}
	for _, request := range requests {
		s.agentQueued(request.AgentID)
	}
	return len(requests), nil
}

// OverdueCapabilityTargetsQuery finds the requests whose target still runs
// after its result was due. It runs several times a second, so it starts from
// the few running targets: their state is a literal because SQLite uses a
// partial index only then. Exported so a test can check its plan.
var OverdueCapabilityTargetsQuery = `SELECT ` + prefixed("c.", agentCommandColumns) + `
		FROM operation_agent_commands c JOIN operation_targets t ON t.operation_id = c.operation_id AND t.host_id = c.host_id
		WHERE c.type = ? AND t.state = 'Running' AND c.result_due_at_ns > 0 AND c.result_due_at_ns <= ?
		ORDER BY c.result_due_at_ns LIMIT ?`

// ListOverdueCapabilityTargets implements resource.CapabilityRepository.
func (s *Store) ListOverdueCapabilityTargets(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	return s.listAgentCommands(ctx, OverdueCapabilityTargetsQuery,
		string(resource.AgentCommandRequest), now.UnixNano(), limit)
}

func (s *Store) listAgentCommands(ctx context.Context, query string, args ...any) ([]resource.AgentCommand, error) {
	if limit, ok := args[len(args)-1].(int); !ok || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("%w: limit must be 1..1000", resource.ErrInvalidResource)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list agent commands: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list agent commands") }()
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
	query := `SELECT 1 FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
		WHERE b.workspace_id = ? AND b.host_id = ? AND b.agent_id = ? AND b.bound_at_ns = ? AND a.revoked_at IS NULL`
	args := []any{c.WorkspaceID, string(c.HostID), c.AgentID, c.BindingEpoch}
	switch {
	case c.Type == resource.AgentCommandCatalogInstall:
		query, args = awaitedInstall+` AND k.operation_id = ? AND k.agent_id = ?`, []any{c.AgentOperationID, c.AgentID}
	case c.BindingEpoch == 0:
		return true, nil
	}
	var one int
	err := s.db.QueryRowContext(ctx, s.bind(query), args...).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("check host binding: %w", err)
	}
	return true, nil
}

// awaitedInstall selects the catalogs (k) whose Host is still bound to the
// agent they were issued to. A catalog.install row names no Host: the catalog
// that awaits its answer does.
const awaitedInstall = `SELECT 1 FROM config_catalogs k
	JOIN agent_host_bindings b ON b.workspace_id = k.workspace_id AND b.host_id = k.host_id AND b.agent_id = k.agent_id
	JOIN agents a ON a.id = b.agent_id WHERE a.revoked_at IS NULL`

// lockBinding is BindingCurrent inside a result's transaction. The updates
// change nothing: they lock the agent and binding rows, so a rebind or
// revocation either committed before and is seen here, or waits for this
// transaction. The agent row is taken first, as revocation takes it.
func (s *Store) lockBinding(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) (bool, error) {
	if c.BindingEpoch == 0 {
		return true, nil
	}
	return s.lockBindingRows(ctx, tx, c.WorkspaceID, c.HostID, c.AgentID, ` AND bound_at_ns = ?`, c.BindingEpoch)
}

// lockBindingRows locks the Host, the agent and their binding, in the order a
// registration and a Host deletion take them; args are the values of the extra
// condition on the binding.
func (s *Store) lockBindingRows(ctx context.Context, tx *sql.Tx, workspaceID domain.WorkspaceID, hostID resource.ID, agentID, extra string, args ...any) (bool, error) {
	if err := s.core.KeepHosts(ctx, tx, workspaceID, hostID); err != nil {
		return false, err
	}
	for _, statement := range []struct {
		query string
		args  []any
	}{
		{`UPDATE agents SET revoked_at = revoked_at WHERE id = ? AND revoked_at IS NULL`, []any{agentID}},
		{`UPDATE agent_host_bindings SET bound_at_ns = bound_at_ns
			WHERE workspace_id = ? AND host_id = ? AND agent_id = ?` + extra, append([]any{workspaceID, string(hostID), agentID}, args...)},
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
//
//nolint:gocognit // predates the limit; split when next reworked
func (s *Store) StoreAgentResult(ctx context.Context, cmd resource.StoreAgentResultCommand) (bool, error) {
	c, state, result, facts, packages := cmd.Command, cmd.State, cmd.Result, cmd.Facts, cmd.Packages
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
	var stale bool
	var targetErr error
	if err := s.inTx(ctx, "agent result", func(ctx context.Context, tx *sql.Tx) error {
		state, result, output := state, result, output // set anew by each try
		current, err := s.lockBinding(ctx, tx, c)
		if err != nil {
			return err
		}
		stale = !current
		if stale {
			state, output = resource.TargetInterrupted, ""
			result = &resource.TargetResult{ErrorClass: resource.ErrorClassStaleAssignment}
		} else {
			if facts != nil {
				if err := s.saveFacts(ctx, tx, *facts, encodedFacts); err != nil {
					return err
				}
			}
			if packages != nil {
				if err := s.savePackages(ctx, tx, *packages); err != nil {
					return err
				}
			}
		}
		targetErr = s.updateTargetTx(ctx, tx, c.WorkspaceID, c.OperationID, c.HostID, state, result, output)
		if targetErr != nil && !errors.Is(targetErr, resource.ErrOperationFinished) {
			return targetErr
		}
		// Facts and the inventory are kept even when the target was already final.
		return nil
	}); err != nil {
		return false, err
	}
	return stale, targetErr
}

// prefixed qualifies a comma-separated column list with a table alias.
func prefixed(alias, columns string) string {
	fields := strings.Split(columns, ",")
	for i, field := range fields {
		fields[i] = alias + strings.TrimSpace(field)
	}
	return strings.Join(fields, ", ")
}
