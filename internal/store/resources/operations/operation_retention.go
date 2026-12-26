package operations

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// UnsweptOperationsQuery finds finished Operations that no retention sweep has
// looked at, oldest first. output_swept is set once the output of a run was
// cleared or it had none: a finished run gets no new output, so it never has to
// be read again. Exported so a test can check its plan.
const UnsweptOperationsQuery = `SELECT workspace_id, id FROM operations
		WHERE output_swept = FALSE AND finished_at IS NOT NULL AND finished_at < ?
		ORDER BY finished_at, id LIMIT ?`

// ExpireOperationOutput implements resource.OutputExpirer (ADR-066). Only
// finished Operations are touched, so a running command never loses output.
// The output and live columns are emptied and output_expired is set; the
// Operation, its encrypted spec, target states, exit codes and error classes
// stay. One audit event per workspace is chained in the same transaction.
func (s *Store) ExpireOperationOutput(ctx context.Context, cutoff time.Time, limit int) (resource.OutputExpiry, error) {
	if cutoff.IsZero() || limit <= 0 {
		return resource.OutputExpiry{}, fmt.Errorf("%w: a cutoff and a positive limit are required", resource.ErrInvalidResource)
	}
	ctx = txn.CleanUp(ctx, s.dialect)
	var byWorkspace map[domain.WorkspaceID][]string
	var order []domain.WorkspaceID
	if err := s.inTx(ctx, "search for expired Operation output", func(ctx context.Context, tx *sql.Tx) error {
		byWorkspace, order = map[domain.WorkspaceID][]string{}, nil
		rows, err := tx.QueryContext(ctx, s.bind(UnsweptOperationsQuery), sqldialect.Time(cutoff), limit)
		if err != nil {
			return fmt.Errorf("find Operations with expired output: %w", err)
		}
		defer func() { sqldialect.CloseRows(rows, s.logger, "expire operation output") }()
		for rows.Next() {
			var workspaceID domain.WorkspaceID
			var id string
			if err := rows.Scan(&workspaceID, &id); err != nil {
				return fmt.Errorf("scan Operation with expired output: %w", err)
			}
			if _, seen := byWorkspace[workspaceID]; !seen {
				order = append(order, workspaceID)
			}
			byWorkspace[workspaceID] = append(byWorkspace[workspaceID], id)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("read Operations with expired output: %w", err)
		}
		return nil
	}); err != nil {
		return resource.OutputExpiry{}, err
	}
	var total resource.OutputExpiry
	for _, workspaceID := range order {
		expired, err := s.expireWorkspaceOutput(ctx, workspaceID, byWorkspace[workspaceID], cutoff)
		if err != nil {
			return total, err
		}
		total.Examined += len(byWorkspace[workspaceID])
		total.Operations += expired.Operations
		total.Targets += expired.Targets
	}
	return total, nil
}

func (s *Store) expireWorkspaceOutput(ctx context.Context, workspaceID domain.WorkspaceID, ids []string, cutoff time.Time) (resource.OutputExpiry, error) {
	return txn.Value(ctx, s.db, s.logger, "Operation output expiry", func(ctx context.Context, tx *sql.Tx) (resource.OutputExpiry, error) {
		var expired resource.OutputExpiry
		for _, id := range ids {
			result, err := tx.ExecContext(ctx, s.bind(`UPDATE operation_targets SET output = '', live = '', output_expired = ?
			WHERE operation_id = ? AND output_expired = ? AND (output <> '' OR live <> '')
			AND EXISTS (SELECT 1 FROM operations o WHERE o.id = operation_targets.operation_id AND o.workspace_id = ?
				AND o.state IN (?, ?, ?, ?, ?, ?) AND o.finished_at < ?)`),
				s.dialect.Bool(true), id, s.dialect.Bool(false), workspaceID,
				string(resource.OperationSucceeded), string(resource.OperationPartiallySucceeded), string(resource.OperationFailed),
				string(resource.OperationCancelled), string(resource.OperationTimedOut), string(resource.OperationInterrupted), sqldialect.Time(cutoff))
			if err != nil {
				return resource.OutputExpiry{}, fmt.Errorf("expire Operation output: %w", err)
			}
			n, err := result.RowsAffected()
			if err != nil {
				return resource.OutputExpiry{}, fmt.Errorf("read Operation output expiry result: %w", err)
			}
			if n > 0 {
				expired.Operations++
				expired.Targets += int(n)
			}
			if _, err := tx.ExecContext(ctx, s.bind(`UPDATE operations SET output_swept = TRUE
			WHERE id = ? AND workspace_id = ? AND output_swept = FALSE AND finished_at < ?`),
				id, workspaceID, sqldialect.Time(cutoff)); err != nil {
				return resource.OutputExpiry{}, fmt.Errorf("mark Operation output as swept: %w", err)
			}
		}
		if expired.Targets > 0 {
			// Counts and the cutoff only: never any output.
			if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: domain.AuditOperationOutputExpired,
				TargetType: domain.AuditTargetOperation, Details: map[string]string{"operations": strconv.Itoa(expired.Operations),
					"targets": strconv.Itoa(expired.Targets), "cutoff": sqldialect.Time(cutoff)}}); err != nil {
				return resource.OutputExpiry{}, err
			}
		}
		return expired, nil
	})
}

// RecordOperationExport implements resource.OperationExportRecorder: one
// chained audit event in its own transaction. The actor comes from ctx.
func (s *Store) RecordOperationExport(ctx context.Context, workspaceID domain.WorkspaceID, operationID resource.ID, targets int) error {
	if workspaceID <= 0 || operationID.Validate() != nil {
		return fmt.Errorf("%w: workspace and Operation ID are required", resource.ErrInvalidResource)
	}
	return s.inTx(ctx, "Operation export audit", func(ctx context.Context, tx *sql.Tx) error {
		if err := s.appendAudit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, Action: domain.AuditOperationExported,
			TargetType: domain.AuditTargetOperation, TargetID: string(operationID), Details: map[string]string{"targets": strconv.Itoa(targets)}}); err != nil {
			return err
		}
		return nil
	})
}
