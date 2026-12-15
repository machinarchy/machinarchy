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

var (
	_ resource.HostFactsRepository        = (*Store)(nil)
	_ resource.HostFactsHistoryRepository = (*Store)(nil)
)

// SaveHostFacts implements resource.HostFactsRepository. It writes only the
// facts tables: the Host row, its generation and its revision do not change.
// Like other system-driven progress it is not audited.
func (s *Store) SaveHostFacts(ctx context.Context, facts resource.HostFacts) error {
	encoded, err := encodeFacts(facts)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin Host facts: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "save Host facts")
	if err := s.saveFacts(ctx, tx, facts, encoded); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit Host facts: %w", err)
	}
	return nil
}

func encodeFacts(facts resource.HostFacts) (string, error) {
	if err := facts.Validate(time.Now()); err != nil {
		return "", err
	}
	return encodeJSON(facts)
}

// saveFacts writes validated, encoded facts and, when they changed, their
// history entry.
func (s *Store) saveFacts(ctx context.Context, tx *sql.Tx, facts resource.HostFacts, encoded string) error {
	// Selecting from managed_hosts drops facts of a Host that is gone or in
	// another workspace. The casts give PostgreSQL the parameter types.
	saved, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_facts (host_id, workspace_id, collected_at_ns, facts)
		SELECT id, workspace_id, CAST(? AS BIGINT), CAST(? AS TEXT) FROM managed_hosts WHERE workspace_id = ? AND id = ?
		ON CONFLICT (host_id) DO UPDATE SET collected_at_ns = excluded.collected_at_ns, facts = excluded.facts
		WHERE excluded.collected_at_ns > managed_host_facts.collected_at_ns`),
		facts.CollectedAt.UnixNano(), encoded, facts.WorkspaceID, string(facts.HostID))
	if err != nil {
		return fmt.Errorf("save Host facts: %w", err)
	}
	// Older, repeated and orphaned facts changed nothing. Otherwise the row
	// just written is locked until commit, so writers of one Host take turns.
	if n, err := saved.RowsAffected(); err != nil {
		return fmt.Errorf("save Host facts: %w", err)
	} else if n == 0 {
		return nil
	}
	return s.recordFactsChange(ctx, tx, facts, encoded)
}

func (s *Store) recordFactsChange(ctx context.Context, tx *sql.Tx, facts resource.HostFacts, encoded string) error {
	fingerprint, err := facts.Fingerprint()
	if err != nil {
		return fmt.Errorf("fingerprint Host facts: %w", err)
	}
	var newest string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT fingerprint FROM managed_host_fact_history
		WHERE host_id = ? ORDER BY collected_at_ns DESC LIMIT 1`), string(facts.HostID)).Scan(&newest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read Host facts history: %w", err)
	}
	if newest == fingerprint {
		return nil
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO managed_host_fact_history
		(host_id, workspace_id, collected_at_ns, fingerprint, facts) VALUES (?, ?, ?, ?, ?)`),
		string(facts.HostID), facts.WorkspaceID, facts.CollectedAt.UnixNano(), fingerprint, encoded); err != nil {
		return fmt.Errorf("add Host facts history: %w", err)
	}
	// The subquery finds nothing, and so nothing is deleted, within the bound.
	if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM managed_host_fact_history WHERE host_id = ? AND collected_at_ns <=
		(SELECT collected_at_ns FROM managed_host_fact_history WHERE host_id = ? ORDER BY collected_at_ns DESC LIMIT 1 OFFSET ?)`),
		string(facts.HostID), string(facts.HostID), resource.MaxFactHistoryPerHost); err != nil {
		return fmt.Errorf("bound Host facts history: %w", err)
	}
	// Changed facts get the Host's config assignments checked early (vision F5).
	// The server's clock is stored, not the Host's.
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO config_host_events (host_id, workspace_id, occurred_at) VALUES (?, ?, ?)
		ON CONFLICT (host_id) DO UPDATE SET occurred_at = excluded.occurred_at`),
		string(facts.HostID), facts.WorkspaceID, sqldialect.Time(time.Now())); err != nil {
		return fmt.Errorf("record Host facts event: %w", err)
	}
	return nil
}

// ListHostFactsHistory implements resource.HostFactsHistoryRepository.
func (s *Store) ListHostFactsHistory(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) ([]resource.HostFacts, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT facts FROM managed_host_fact_history
		WHERE workspace_id = ? AND host_id = ? ORDER BY collected_at_ns DESC LIMIT ?`),
		workspaceID, string(hostID), resource.MaxFactHistoryPerHost)
	if err != nil {
		return nil, fmt.Errorf("list Host facts history: %w", err)
	}
	defer func() { _ = rows.Close() }()
	history := []resource.HostFacts{}
	for rows.Next() {
		var encoded string
		if err := rows.Scan(&encoded); err != nil {
			return nil, fmt.Errorf("list Host facts history: %w", err)
		}
		facts := resource.HostFacts{}
		if err := decodeJSON(encoded, &facts); err != nil {
			return nil, err
		}
		facts.WorkspaceID, facts.HostID = workspaceID, hostID
		history = append(history, facts)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list Host facts history: %w", err)
	}
	return history, nil
}

// PruneHostFactsHistory implements resource.HostFactsHistoryRepository.
func (s *Store) PruneHostFactsHistory(ctx context.Context, cutoff time.Time, limit int) (int64, error) {
	pruned, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM managed_host_fact_history WHERE (host_id, collected_at_ns) IN
		(SELECT h.host_id, h.collected_at_ns FROM managed_host_fact_history h
		WHERE h.collected_at_ns < ? AND h.collected_at_ns <
			(SELECT MAX(n.collected_at_ns) FROM managed_host_fact_history n WHERE n.host_id = h.host_id)
		ORDER BY h.collected_at_ns LIMIT ?)`), cutoff.UnixNano(), limit)
	if err != nil {
		return 0, fmt.Errorf("prune Host facts history: %w", err)
	}
	n, err := pruned.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("prune Host facts history: %w", err)
	}
	return n, nil
}

// GetHostFacts implements resource.HostFactsRepository.
func (s *Store) GetHostFacts(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (*resource.HostFacts, error) {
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
func (s *Store) ListHostFacts(ctx context.Context, workspaceID domain.WorkspaceID, hostIDs []resource.ID) (map[resource.ID]*resource.HostFacts, error) {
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
