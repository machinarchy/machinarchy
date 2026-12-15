package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// Dispatch progress (resource.DispatchRepository). Like other target
// progress these writes are not audited (AUDIT/20 F20-05, owner decision).

const externalTarget = `(t.launch <> '' OR EXISTS (SELECT 1 FROM operation_agent_commands c
	WHERE c.operation_id = t.operation_id AND c.host_id = t.host_id AND c.type = 'operation.request'))`

// ListActiveOperationKeys implements resource.DispatchRepository.
func (s *Store) ListActiveOperationKeys(ctx context.Context, after resource.OperationKey, now time.Time, limit int) ([]resource.OperationKey, error) {
	if limit < 1 || limit > 500 {
		return nil, fmt.Errorf("%w: limit must be 1..500", resource.ErrInvalidResource)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT o.workspace_id, o.id FROM operations o
		LEFT JOIN operation_approvals a ON a.operation_id = o.id
		WHERE (o.state IN (?, ?, ?) OR (o.state = ? AND a.expires_at <= ?))
		AND (o.workspace_id > ? OR (o.workspace_id = ? AND o.id > ?))
		ORDER BY o.workspace_id, o.id LIMIT ?`),
		string(resource.OperationQueued), string(resource.OperationRunning), string(resource.OperationCancelRequested),
		string(resource.OperationPendingApproval), sqldialect.Time(now),
		after.WorkspaceID, after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list active Operations: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list active Operations") }()
	var keys []resource.OperationKey
	for rows.Next() {
		var key resource.OperationKey
		if err := rows.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, fmt.Errorf("scan active Operation: %w", err)
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

// GetDispatchState implements resource.DispatchRepository.
func (s *Store) GetDispatchState(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID) (resource.DispatchState, error) {
	var result resource.DispatchState
	state, err := s.GetOperationState(ctx, workspaceID, operationID)
	if err != nil {
		return result, err
	}
	result.State = state
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT t.host_id, t.state, t.error_class, t.dispatch_attempt, t.dispatch_lease_ns,
		CASE WHEN `+externalTarget+` THEN 1 ELSE 0 END
		FROM operation_targets t WHERE t.operation_id = ? ORDER BY t.host_id`), string(operationID))
	if err != nil {
		return result, fmt.Errorf("read Operation dispatch state: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "read Operation dispatch state") }()
	for rows.Next() {
		var target resource.DispatchTarget
		var hostID, targetState string
		var lease int64
		var external int
		if err := rows.Scan(&hostID, &targetState, &target.ErrorClass, &target.Attempt, &lease, &external); err != nil {
			return result, fmt.Errorf("scan Operation dispatch state: %w", err)
		}
		target.HostID, target.State, target.External = resource.ID(hostID), resource.TargetState(targetState), external == 1
		if lease > 0 {
			target.LeaseExpiresAt = time.Unix(0, lease).UTC()
		}
		result.Targets = append(result.Targets, target)
	}
	return result, rows.Err()
}

// dispatchTx runs one fenced target write.
func (s *Store) dispatchTx(ctx context.Context, what string, workspaceID domain.WorkspaceID, operationID resource.ID, write func(*sql.Tx) (sql.Result, error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin %s: %w", what, err)
	}
	defer sqldialect.Rollback(tx, s.logger, what)
	if fence, ok := resource.LeaseFenceFromContext(ctx); ok {
		if err := s.verifyLeaseFence(ctx, tx, fence, workspaceID, operationID); err != nil {
			return err
		}
	}
	updated, err := write(tx)
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	if err := s.finishedUnlessUpdated(ctx, tx, updated, workspaceID, operationID); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit %s: %w", what, err)
	}
	return nil
}

// StartTargetDispatch implements resource.DispatchRepository.
func (s *Store) StartTargetDispatch(ctx context.Context, cmd resource.StartTargetDispatchCommand) error {
	workspaceID, operationID, hostID, owner, leaseUntil := cmd.WorkspaceID, cmd.OperationID, cmd.HostID, cmd.Owner, cmd.LeaseUntil
	if workspaceID <= 0 || operationID.Validate() != nil || hostID.Validate() != nil || owner == "" || leaseUntil.IsZero() {
		return fmt.Errorf("%w: workspace, Operation, host, owner and lease are required", resource.ErrInvalidResource)
	}
	return s.dispatchTx(ctx, "target dispatch", workspaceID, operationID, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET state = ?, dispatch_attempt = 1, dispatch_owner = ?, dispatch_lease_ns = ?
			WHERE operation_id = ? AND host_id = ? AND state = ?
			AND EXISTS (SELECT 1 FROM operations WHERE id = ? AND workspace_id = ? AND state = ?)`),
			string(resource.TargetRunning), owner, leaseUntil.UTC().UnixNano(), string(operationID), string(hostID),
			string(resource.TargetPending), string(operationID), workspaceID, string(resource.OperationRunning))
	})
}

// RenewTargetLease implements resource.DispatchRepository.
func (s *Store) RenewTargetLease(ctx context.Context, cmd resource.RenewTargetLeaseCommand) error {
	return s.setTargetLease(ctx, cmd.WorkspaceID, cmd.OperationID, cmd.HostID, cmd.Owner, cmd.Attempt, cmd.LeaseUntil.UTC().UnixNano())
}

// ReleaseTargetLease implements resource.DispatchRepository.
func (s *Store) ReleaseTargetLease(ctx context.Context, cmd resource.ReleaseTargetLeaseCommand) error {
	return s.setTargetLease(ctx, cmd.WorkspaceID, cmd.OperationID, cmd.HostID, cmd.Owner, cmd.Attempt, 0)
}

func (s *Store) setTargetLease(ctx context.Context, workspaceID domain.WorkspaceID, operationID, hostID resource.ID, owner string, attempt int, lease int64) error {
	return s.dispatchTx(ctx, "target lease", workspaceID, operationID, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET dispatch_lease_ns = ?
			WHERE operation_id = ? AND host_id = ? AND state = ? AND dispatch_owner = ? AND dispatch_attempt = ?
			AND EXISTS (SELECT 1 FROM operations WHERE id = ? AND workspace_id = ? AND state IN (?, ?))`),
			lease, string(operationID), string(hostID), string(resource.TargetRunning), owner, attempt,
			string(operationID), workspaceID, string(resource.OperationRunning), string(resource.OperationCancelRequested))
	})
}

// ExpireTargetDispatch implements resource.DispatchRepository.
func (s *Store) ExpireTargetDispatch(ctx context.Context, cmd resource.ExpireTargetDispatchCommand) error {
	workspaceID, operationID, hostID, attempt, now := cmd.WorkspaceID, cmd.OperationID, cmd.HostID, cmd.Attempt, cmd.Now
	return s.dispatchTx(ctx, "target dispatch expiry", workspaceID, operationID, func(tx *sql.Tx) (sql.Result, error) {
		return tx.ExecContext(ctx, s.bind(`UPDATE operation_targets AS t SET state = ?, error_class = ?
			WHERE t.operation_id = ? AND t.host_id = ? AND t.state = ? AND t.dispatch_attempt = ? AND t.dispatch_lease_ns <= ?
			AND NOT `+externalTarget+`
			AND EXISTS (SELECT 1 FROM operations WHERE id = ? AND workspace_id = ? AND state IN (?, ?))`),
			string(resource.TargetInterrupted), resource.ErrorClassDispatchLost, string(operationID), string(hostID),
			string(resource.TargetRunning), attempt, now.UTC().UnixNano(),
			string(operationID), workspaceID, string(resource.OperationRunning), string(resource.OperationCancelRequested))
	})
}

// CompleteTargetAttempt implements resource.DispatchRepository.
func (s *Store) CompleteTargetAttempt(ctx context.Context, cmd resource.CompleteTargetAttemptCommand) error {
	workspaceID, operationID, hostID, attempt, state, result := cmd.WorkspaceID, cmd.OperationID, cmd.HostID, cmd.Attempt, cmd.State, cmd.Result
	if attempt < 1 {
		return fmt.Errorf("%w: an attempt number is required", resource.ErrInvalidResource)
	}
	if err := validateTargetUpdate(workspaceID, operationID, hostID, state); err != nil {
		return err
	}
	result = resource.NormalizeTargetResult(result)
	output, err := s.encryptTargetOutput(ctx, workspaceID, operationID, hostID, result)
	if err != nil {
		return fmt.Errorf("encrypt Operation target output: %w", err)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Operation target result: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "Operation target result")
	// The row is locked by this no-op write, so the attempt cannot change
	// between the check and the result.
	matched, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET dispatch_attempt = dispatch_attempt
		WHERE operation_id = ? AND host_id = ? AND dispatch_attempt = ?`), string(operationID), string(hostID), attempt)
	if err != nil {
		return fmt.Errorf("check Operation target attempt: %w", err)
	}
	if n, err := matched.RowsAffected(); err != nil {
		return fmt.Errorf("check Operation target attempt: %w", err)
	} else if n == 0 {
		var exists int
		err := tx.QueryRowContext(ctx, s.bind(`SELECT 1 FROM operations WHERE id = ? AND workspace_id = ?`), string(operationID), workspaceID).Scan(&exists)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrOperationNotFound
		}
		if err != nil {
			return fmt.Errorf("inspect Operation for target result: %w", err)
		}
		return resource.ErrOperationFinished
	}
	if err := s.updateTargetTx(ctx, tx, workspaceID, operationID, hostID, state, result, output); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Operation target result: %w", err)
	}
	return nil
}
