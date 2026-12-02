package resources

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqlx"
)

var _ resource.FactsRefreshRepository = (*Store)(nil)

// ListHostsDueForFacts implements resource.FactsRefreshRepository.
//
// A refresh is recognised as a capability Operation with no creator, of
// system.facts: only the Control Manager's refreshes have no creator, and
// each looks for its own capability.
func (s *Store) ListHostsDueForFacts(ctx context.Context, cutoff time.Time, unbound bool, after resource.HostKey, limit int) ([]resource.FactsDueHost, error) {
	if cutoff.IsZero() || limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("%w: a cutoff and a limit of 1..1000 are required", resource.ErrInvalidResource)
	}
	const bound = `EXISTS (SELECT 1 FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id AND a.revoked_at IS NULL
		WHERE b.host_id = h.id AND b.workspace_id = h.workspace_id)`
	onlyBound := ` AND ` + bound
	if unbound {
		onlyBound = ""
	}
	// The concatenated parts are constants.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT h.workspace_id, h.id, CASE WHEN `+bound+` THEN 1 ELSE 0 END FROM managed_hosts h
		LEFT JOIN managed_host_facts f ON f.host_id = h.id
		WHERE h.desired_presence = ? AND h.deletion_timestamp IS NULL AND h.access_profile_id <> ''`+onlyBound+`
		AND (f.host_id IS NULL OR f.collected_at_ns <= ?)
		AND NOT EXISTS (SELECT 1 FROM operation_targets t JOIN operations o ON o.id = t.operation_id
			WHERE t.host_id = h.id AND o.workspace_id = h.workspace_id AND o.kind = ?
			AND o.actor_user_id = 0 AND o.actor_token_id = 0 AND o.capability IN ('', ?)
			AND (o.state IN (?, ?, ?, ?) OR o.created_at > ?))
		AND (h.workspace_id > ? OR (h.workspace_id = ? AND h.id > ?))
		ORDER BY h.workspace_id, h.id LIMIT ?`),
		string(resource.PresenceManaged), cutoff.UnixNano(), string(resource.OperationKindCapability), agentv1.CapabilitySystemFacts,
		string(resource.OperationPendingApproval), string(resource.OperationQueued), string(resource.OperationRunning),
		string(resource.OperationCancelRequested), sqlx.Time(cutoff),
		after.WorkspaceID, after.WorkspaceID, string(after.ID), limit)
	if err != nil {
		return nil, fmt.Errorf("list Hosts due for facts: %w", err)
	}
	defer sqlx.CloseRows(rows, s.logger, "list Hosts due for facts")
	var due []resource.FactsDueHost
	for rows.Next() {
		var host resource.FactsDueHost
		var id string
		var isBound int
		if err := rows.Scan(&host.WorkspaceID, &id, &isBound); err != nil {
			return nil, fmt.Errorf("scan Host due for facts: %w", err)
		}
		host.ID, host.AgentBound = resource.ID(id), isBound == 1
		due = append(due, host)
	}
	return due, rows.Err()
}
