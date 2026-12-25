package accounts

import (
	"context"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ domain.LoginFailurePruner = (*Store)(nil)

// PruneLoginFailures implements domain.LoginFailurePruner: one bounded delete.
// On PostgreSQL it takes only rows that nobody holds: several rows locked in no
// fixed order would otherwise deadlock with a sign-in.
func (s *Store) PruneLoginFailures(ctx context.Context, now time.Time, limit int) (int, error) {
	if limit <= 0 {
		return 0, fmt.Errorf("%w: prune limit must be positive", domain.ErrInvalidInput)
	}
	finished := `SELECT scope, subject FROM login_failures WHERE window_started_at_ns < ? AND blocked_until_ns < ? LIMIT ?`
	if s.dialect == sqldialect.PostgreSQL {
		finished += ` FOR UPDATE SKIP LOCKED`
	}
	result, err := s.db.ExecContext(ctx, s.bind(`DELETE FROM login_failures WHERE (scope, subject) IN (`+finished+`)`),
		now.Add(-domain.MaxLoginFailureWindow).UnixNano(), now.UnixNano(), limit)
	if err != nil {
		return 0, fmt.Errorf("prune login failures: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("count pruned login failures: %w", err)
	}
	return int(n), nil
}
