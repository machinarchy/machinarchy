package hosts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// EndAgentIdentities revokes the agents bound to a Host, except the one that
// takes their place ("" when none does), and returns their IDs: an identity
// ends with its Host (ADR-134 §5). The caller audits each in the same
// transaction.
func EndAgentIdentities(ctx context.Context, tx *sql.Tx, dialect sqldialect.Dialect, hostID, except string, now time.Time) ([]string, error) {
	rows, err := tx.QueryContext(ctx, dialect.Bind(`UPDATE agents SET revoked_at = ? WHERE revoked_at IS NULL AND id <> ?
		AND id IN (SELECT agent_id FROM agent_host_bindings WHERE host_id = ?) RETURNING id`), sqldialect.Time(now), except, hostID)
	if err != nil {
		return nil, fmt.Errorf("end the Host's agent identity: %w", err)
	}
	var ended []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
			return nil, fmt.Errorf("end the Host's agent identity: %w", err)
		}
		ended = append(ended, id)
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil {
		return nil, fmt.Errorf("end the Host's agent identity: %w", err)
	}
	return ended, nil
}
