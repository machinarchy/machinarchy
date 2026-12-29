package agents

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// HostsWithEndedAgentLease returns the Hosts bound to an agent that is not
// revoked and whose lease ended after `after` and at or before `until`.
func (s *Store) HostsWithEndedAgentLease(ctx context.Context, after, until time.Time) ([]resource.HostKey, error) {
	rows, err := s.db.QueryContext(ctx, s.dialect.Bind(`SELECT b.workspace_id, b.host_id FROM agents a JOIN agent_host_bindings b ON b.agent_id = a.id
		WHERE a.revoked_at IS NULL AND a.lease_expires_at > ? AND a.lease_expires_at <= ? ORDER BY b.workspace_id, b.host_id`),
		sqldialect.Time(after), sqldialect.Time(until))
	if err != nil {
		return nil, fmt.Errorf("read ended agent leases: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "read ended agent leases") }()
	return collect(rows, func(row interface{ Scan(...any) error }) (*resource.HostKey, error) {
		var key resource.HostKey
		if err := row.Scan(&key.WorkspaceID, &key.ID); err != nil {
			return nil, err
		}
		return &key, nil
	})
}

// checkReconnected asks for a check of the Host of an agent that came back.
func (s *Store) checkReconnected(ctx context.Context, id string, now time.Time) error {
	return s.inTx(ctx, "agent reconnect", func(ctx context.Context, tx *sql.Tx) error {
		host, err := s.boundHostID(ctx, tx, id)
		if err != nil || host == "" {
			return err
		}
		return s.queueHostReconcile(ctx, tx, host, "agent-reconnected", now)
	})
}
