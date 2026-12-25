package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/store/txn"
)

const (
	deliveredRetention   = 7 * 24 * time.Hour
	quarantinedRetention = 30 * 24 * time.Hour
)

// Each query deletes the oldest events of one consumer group that ended before
// a time, unless another group still needs them. Both read a range of
// idx_outbox_delivery_poll, so a pass does not read the events it keeps.
const (
	pruneKept = ` AND NOT EXISTS (SELECT 1 FROM outbox_deliveries k WHERE k.event_id = d.event_id
			AND ((k.delivered_at_ns = 0 AND k.quarantined_at_ns = 0) OR k.delivered_at_ns > ? OR k.quarantined_at_ns > ?))`
	pruneDelivered = `DELETE FROM outbox_events WHERE event_id IN (SELECT d.event_id FROM outbox_deliveries d
		WHERE d.consumer_group = ? AND d.delivered_at_ns > 0 AND d.delivered_at_ns <= ?` + pruneKept + `
		ORDER BY d.delivered_at_ns LIMIT ?)`
	pruneQuarantined = `DELETE FROM outbox_events WHERE event_id IN (SELECT d.event_id FROM outbox_deliveries d
		WHERE d.consumer_group = ? AND d.delivered_at_ns = 0 AND d.quarantined_at_ns > 0 AND d.quarantined_at_ns <= ?` + pruneKept + `
		ORDER BY d.quarantined_at_ns LIMIT ?)`
)

// Prune implements eventing.OutboxStore. Every statement commits by itself, so
// a pass that is stopped keeps what it did.
func (s *Store) Prune(ctx context.Context, now time.Time, limit int) (int64, error) {
	if limit < 1 {
		return 0, errors.New("outbox prune requires a positive limit")
	}
	delivered, quarantined := now.Add(-deliveredRetention).UnixNano(), now.Add(-quarantinedRetention).UnixNano()
	var total int64
	for group := ""; ; {
		// The next group in index order: a group nobody lists here is
		// cleaned up too.
		var next sql.NullString
		if err := txn.Run(txn.CleanUp(ctx, s.dialect), s.db, s.logger, "search for outbox consumer groups", func(ctx context.Context, tx *sql.Tx) error {
			return tx.QueryRowContext(ctx, s.bind(`SELECT MIN(consumer_group) FROM outbox_deliveries WHERE consumer_group > ?`), group).Scan(&next)
		}); err != nil {
			return total, fmt.Errorf("find outbox consumer groups: %w", err)
		}
		if !next.Valid {
			return total, nil
		}
		group = next.String
		for _, statement := range []struct {
			query  string
			before int64
		}{{pruneDelivered, delivered}, {pruneQuarantined, quarantined}} {
			count, err := txn.Delete(ctx, s.db, s.dialect, s.logger, "prune retained outbox events", statement.query, group, statement.before, delivered, quarantined, int64(limit)-total)
			if err != nil {
				return total, err
			}
			if total += count; total >= int64(limit) {
				return total, nil
			}
		}
	}
}
