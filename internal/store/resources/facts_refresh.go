package resources

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqlx"
)

var _ resource.FactsRefreshRepository = (*Store)(nil)

// ListHostsDueForFacts implements resource.FactsRefreshRepository.
//
// A refresh is recognised as a capability Operation with no creator: only the
// Control Manager's fact refresh creates one. Another system-created
// capability Operation would need its own mark first.
func (s *Store) ListHostsDueForFacts(ctx context.Context, cutoff time.Time, after resource.HostKey, limit int) ([]resource.HostKey, error) {
	if cutoff.IsZero() || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("%w: a cutoff and a limit of 1..1000 are required", resource.ErrInvalidResource)
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT h.workspace_id, h.id FROM managed_hosts h
		JOIN agent_host_bindings b ON b.host_id = h.id AND b.workspace_id = h.workspace_id
		JOIN agents a ON a.id = b.agent_id AND a.revoked_at IS NULL
		LEFT JOIN managed_host_facts f ON f.host_id = h.id
		WHERE h.desired_presence = ? AND h.deletion_timestamp IS NULL AND h.access_profile_id <> ''
		AND (f.host_id IS NULL OR f.collected_at_ns <= ?)
		AND NOT EXISTS (SELECT 1 FROM operation_targets t JOIN operations o ON o.id = t.operation_id
			WHERE t.host_id = h.id AND o.workspace_id = h.workspace_id AND o.kind = ?
			AND o.actor_user_id = 0 AND o.actor_token_id = 0
			AND (o.state IN (?, ?, ?, ?) OR o.created_at > ?))
		AND (h.workspace_id > ? OR (h.workspace_id = ? AND h.id > ?))
		ORDER BY h.workspace_id, h.id LIMIT ?`),
		string(resource.PresenceManaged), cutoff.UnixNano(), string(resource.OperationKindCapability),
		string(resource.OperationPendingApproval), string(resource.OperationQueued), string(resource.OperationRunning),
		string(resource.OperationCancelRequested), sqlx.Time(cutoff),
		after.WorkspaceID, after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list Hosts due for facts: %w", err)
	}
	defer sqlx.CloseRows(rows, s.logger, "list Hosts due for facts")
	var keys []resource.HostKey
	for rows.Next() {
		var key resource.HostKey
		var id string
		if err := rows.Scan(&key.WorkspaceID, &id); err != nil {
			return nil, fmt.Errorf("scan Host due for facts: %w", err)
		}
		key.ID = resource.ID(id)
		keys = append(keys, key)
	}
	return keys, rows.Err()
}
