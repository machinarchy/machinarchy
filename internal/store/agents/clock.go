package agents

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"time"

	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// RecordAgentClock implements resource.AgentStore.
func (s *Store) RecordAgentClock(ctx context.Context, id string, off time.Duration, now time.Time) error {
	// The column holds 32 bits on PostgreSQL; a clock can be further off.
	seconds := max(math.MinInt32, min(math.MaxInt32, int64(off.Round(time.Second)/time.Second)))
	return s.inTx(ctx, "wrong agent clock", func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agents SET clock_off_seconds = ?, clock_off_at = ?
			WHERE id = ? AND revoked_at IS NULL AND lease_expires_at < ? AND (clock_off_at IS NULL OR clock_off_at <= ?)`),
			seconds, sqldialect.Time(now), id, sqldialect.Time(now), sqldialect.Time(now.Add(-time.Minute)))
		if err != nil {
			return fmt.Errorf("record agent clock: %w", err)
		}
		written, err := result.RowsAffected()
		if err != nil || written == 0 {
			return err
		}
		host, err := s.boundHostID(ctx, tx, id)
		if err != nil || host == "" {
			return err
		}
		return s.queueHostReconcile(ctx, tx, host, "agent-clock", now)
	})
}
