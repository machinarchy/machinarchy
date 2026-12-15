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

// SaveHostExecutor implements resource.HostExecutorRepository. Like facts it
// does not change the Host row and is not audited.
func (s *Store) SaveHostExecutor(ctx context.Context, record resource.HostExecutor) (bool, error) {
	if err := record.Validate(); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin Host executor: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "save Host executor")
	previous, err := s.getExecutor(ctx, tx, record.WorkspaceID, record.HostID)
	if err != nil && !errors.Is(err, resource.ErrHostExecutorNotFound) {
		return false, err
	}
	// Selecting from managed_hosts drops the record of a Host that is gone.
	saved, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_executors (host_id, workspace_id, host_generation, state, version, protocol, checked_at_ns)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS INTEGER), CAST(? AS BIGINT)
		FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET host_generation = excluded.host_generation, state = excluded.state,
		version = excluded.version, protocol = excluded.protocol, checked_at_ns = excluded.checked_at_ns`),
		record.HostGeneration, string(record.State), record.Version, record.Protocol, record.CheckedAt.UnixNano(),
		record.WorkspaceID, string(record.HostID))
	if err != nil {
		return false, fmt.Errorf("save Host executor: %w", err)
	}
	written, err := saved.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("save Host executor: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit Host executor: %w", err)
	}
	changed := written > 0 && (previous == nil || previous.State != record.State || previous.Version != record.Version ||
		previous.HostGeneration != record.HostGeneration)
	return changed, nil
}

// GetHostExecutor implements resource.HostExecutorRepository.
func (s *Store) GetHostExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostExecutor, error) {
	return s.getExecutor(ctx, s.db, workspaceID, hostID)
}

type rowQuerier interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func (s *Store) getExecutor(ctx context.Context, q rowQuerier, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostExecutor, error) {
	record := resource.HostExecutor{WorkspaceID: workspaceID, HostID: hostID}
	var checked int64
	var state string
	err := q.QueryRowContext(ctx, s.bind(`SELECT host_generation, state, version, protocol, checked_at_ns
		FROM managed_host_executors WHERE workspace_id = ? AND host_id = ?`), workspaceID, string(hostID)).
		Scan(&record.HostGeneration, &state, &record.Version, &record.Protocol, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostExecutorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Host executor: %w", err)
	}
	record.State, record.CheckedAt = resource.ExecutorState(state), time.Unix(0, checked).UTC()
	return &record, nil
}
