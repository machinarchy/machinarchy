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

// SaveHostRootExecutor implements resource.HostRootExecutorRepository. Like
// the executor record it does not change the Host row and is not audited.
func (s *Store) SaveHostRootExecutor(ctx context.Context, record resource.HostRootExecutor) (bool, error) {
	if err := record.Validate(); err != nil {
		return false, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin Host root executor: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "save Host root executor")
	previous, err := s.getRootExecutor(ctx, tx, record.WorkspaceID, record.HostID)
	if err != nil && !errors.Is(err, resource.ErrHostRootExecutorNotFound) {
		return false, err
	}
	if record.Version == "" && previous != nil && previous.State == record.State && previous.HostGeneration == record.HostGeneration {
		record.Version = previous.Version
	}
	// Selecting from managed_hosts drops the record of a Host that is gone.
	saved, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_root_executors (host_id, workspace_id, host_generation, state, version, checked_at_ns)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS TEXT), CAST(? AS TEXT), CAST(? AS BIGINT)
		FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET host_generation = excluded.host_generation, state = excluded.state,
		version = excluded.version, checked_at_ns = excluded.checked_at_ns`),
		record.HostGeneration, string(record.State), record.Version, record.CheckedAt.UnixNano(),
		record.WorkspaceID, string(record.HostID))
	if err != nil {
		return false, fmt.Errorf("save Host root executor: %w", err)
	}
	written, err := saved.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("save Host root executor: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit Host root executor: %w", err)
	}
	changed := written > 0 && (previous == nil || previous.State != record.State || previous.Version != record.Version ||
		previous.HostGeneration != record.HostGeneration)
	return changed, nil
}

// GetHostRootExecutor implements resource.HostRootExecutorRepository.
func (s *Store) GetHostRootExecutor(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostRootExecutor, error) {
	return s.getRootExecutor(ctx, s.db, workspaceID, hostID)
}

func (s *Store) getRootExecutor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostRootExecutor, error) {
	record := resource.HostRootExecutor{WorkspaceID: workspaceID, HostID: hostID}
	var checked int64
	var state string
	err := q.QueryRowContext(ctx, s.bind(`SELECT host_generation, state, version, checked_at_ns
		FROM managed_host_root_executors WHERE workspace_id = ? AND host_id = ?`), workspaceID, string(hostID)).
		Scan(&record.HostGeneration, &state, &record.Version, &checked)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostRootExecutorNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Host root executor: %w", err)
	}
	record.State, record.CheckedAt = resource.RootExecutorState(state), time.Unix(0, checked).UTC()
	return &record, nil
}
