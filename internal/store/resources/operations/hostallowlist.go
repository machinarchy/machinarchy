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
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// SaveHostAllowList implements resource.HostAllowListRepository. Like the root
// executor record it does not change the Host row and is not audited.
func (s *Store) SaveHostAllowList(ctx context.Context, list resource.HostAllowList) error {
	if err := list.Validate(); err != nil {
		return err
	}
	service := 0
	if list.Service {
		service = 1
	}
	return txn.Run(ctx, s.db, s.logger, "save Host allow list", func(ctx context.Context, tx *sql.Tx) error {
		// Selecting from managed_hosts drops the record of a Host that is gone.
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_allow_lists (host_id, workspace_id, host_generation, service, list_lines, seen_at_ns)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS INTEGER), CAST(? AS TEXT), CAST(? AS BIGINT)
		FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET host_generation = excluded.host_generation, service = excluded.service,
		list_lines = excluded.list_lines, seen_at_ns = excluded.seen_at_ns`),
			list.HostGeneration, service, strings.Join(list.Lines, "\n"), list.SeenAt.UnixNano(),
			list.WorkspaceID, string(list.HostID)); err != nil {
			return fmt.Errorf("save Host allow list: %w", err)
		}
		return nil
	})
}

// GetHostAllowList implements resource.HostAllowListRepository.
func (s *Store) GetHostAllowList(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostAllowList, error) {
	list := resource.HostAllowList{WorkspaceID: workspaceID, HostID: hostID}
	var service int
	var lines string
	var seen int64
	err := s.core.Reader(ctx).QueryRowContext(ctx, s.bind(`SELECT host_generation, service, list_lines, seen_at_ns
		FROM managed_host_allow_lists WHERE workspace_id = ? AND host_id = ?`), workspaceID, string(hostID)).
		Scan(&list.HostGeneration, &service, &lines, &seen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostAllowListNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Host allow list: %w", err)
	}
	list.Service, list.SeenAt = service != 0, time.Unix(0, seen).UTC()
	if lines != "" {
		list.Lines = strings.Split(lines, "\n")
	}
	return &list, nil
}
