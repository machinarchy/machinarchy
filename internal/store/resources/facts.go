package resources

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

var _ resource.HostFactsRepository = (*Store)(nil)

// SaveHostFacts implements resource.HostFactsRepository. It writes only the
// facts table: the Host row, its generation and its revision do not change.
// Like other system-driven progress it is not audited.
func (s *Store) SaveHostFacts(ctx context.Context, facts resource.HostFacts) error {
	encoded, err := encodeFacts(facts)
	if err != nil {
		return err
	}
	return s.saveFacts(ctx, s.db, facts, encoded)
}

func encodeFacts(facts resource.HostFacts) (string, error) {
	if err := facts.Validate(time.Now()); err != nil {
		return "", err
	}
	return encodeJSON(facts)
}

// saveFacts writes validated, encoded facts on the database or in a
// transaction.
func (s *Store) saveFacts(ctx context.Context, db interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, facts resource.HostFacts, encoded string) error {
	// Selecting from managed_hosts drops facts of a Host that is gone or in
	// another workspace. The casts give PostgreSQL the parameter types.
	_, err := db.ExecContext(ctx, s.bind(`INSERT INTO managed_host_facts (host_id, workspace_id, collected_at_ns, facts)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS TEXT) FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET collected_at_ns = excluded.collected_at_ns, facts = excluded.facts
		WHERE excluded.collected_at_ns > managed_host_facts.collected_at_ns`),
		facts.CollectedAt.UnixNano(), encoded, facts.WorkspaceID, string(facts.HostID))
	if err != nil {
		return fmt.Errorf("save Host facts: %w", err)
	}
	return nil
}

// GetHostFacts implements resource.HostFactsRepository.
func (s *Store) GetHostFacts(ctx context.Context, workspaceID int, hostID resource.ID) (*resource.HostFacts, error) {
	var encoded string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT facts FROM managed_host_facts WHERE workspace_id = ? AND host_id = ?`),
		workspaceID, string(hostID)).Scan(&encoded)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostFactsNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get Host facts: %w", err)
	}
	facts := &resource.HostFacts{}
	if err := decodeJSON(encoded, facts); err != nil {
		return nil, err
	}
	facts.WorkspaceID, facts.HostID = workspaceID, hostID
	return facts, nil
}

// ListHostFacts implements resource.HostFactsRepository.
func (s *Store) ListHostFacts(ctx context.Context, workspaceID int, hostIDs []resource.ID) (map[resource.ID]*resource.HostFacts, error) {
	if len(hostIDs) > resource.MaxPageSize {
		return nil, fmt.Errorf("%w: facts are read for at most %d Hosts at once", resource.ErrInvalidResource, resource.MaxPageSize)
	}
	found := make(map[resource.ID]*resource.HostFacts, len(hostIDs))
	if len(hostIDs) == 0 {
		return found, nil
	}
	args := []any{workspaceID}
	for _, id := range hostIDs {
		args = append(args, string(id))
	}
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT host_id, facts FROM managed_host_facts WHERE workspace_id = ? AND host_id IN (`+
		placeholders(len(hostIDs))+`)`), args...)
	if err != nil {
		return nil, fmt.Errorf("list Host facts: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, encoded string
		if err := rows.Scan(&id, &encoded); err != nil {
			return nil, fmt.Errorf("list Host facts: %w", err)
		}
		facts := &resource.HostFacts{}
		if err := decodeJSON(encoded, facts); err != nil {
			return nil, err
		}
		facts.WorkspaceID, facts.HostID = workspaceID, resource.ID(id)
		found[facts.HostID] = facts
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list Host facts: %w", err)
	}
	return found, nil
}
