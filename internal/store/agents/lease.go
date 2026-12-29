package agents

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

// recordShared audits that two machines use one identity, and has the state
// of its Host looked at again.
func (s *Store) recordShared(ctx context.Context, id string, now time.Time) error {
	return s.inTx(ctx, "shared agent identity", func(ctx context.Context, tx *sql.Tx) error {
		host, err := s.boundHostID(ctx, tx, id)
		if err != nil {
			return err
		}
		if host != "" {
			if err := s.queueHostReconcile(ctx, tx, host, "agent-shared", now); err != nil {
				return err
			}
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, Action: domain.AuditAgentShared,
			TargetType: domain.AuditTargetAgent, TargetID: id, Details: map[string]string{"host_id": host}})
	})
}

// RenewAgentLease extends a live agent's lease.
func (s *Store) RenewAgentLease(ctx context.Context, cmd resource.RenewAgentLeaseCommand) error {
	id, leaseID, expiresAt, now, clientCert := cmd.AgentID, cmd.LeaseID, cmd.ExpiresAt, cmd.Now, cmd.ClientCert
	// A renewal after the lease ran out is a reconnect: the config assignments
	// of the bound Host are checked early (vision F5). It is recorded before the
	// renewal, so a failure leaves the lease expired and the retry records it.
	reconnect, err := s.db.ExecContext(ctx, s.dialect.Bind(`INSERT INTO config_host_events (host_id, workspace_id, occurred_at)
		SELECT b.host_id, b.workspace_id, CAST(? AS TEXT) FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
		WHERE a.id = ? AND a.revoked_at IS NULL AND a.lease_expires_at < ?
		ON CONFLICT (host_id) DO UPDATE SET occurred_at = excluded.occurred_at`),
		sqldialect.Time(now), id, sqldialect.Time(now))
	if err != nil {
		return fmt.Errorf("record agent reconnect: %w", err)
	}
	// No row: the lease had not run out, or the agent has no Host.
	back, err := reconnect.RowsAffected()
	if err != nil {
		return fmt.Errorf("record agent reconnect: %w", err)
	}
	// Every expression reads the row as it was before the update, so two
	// renewals at the same moment, on two replicas too, are judged one after
	// the other.
	var shared sql.NullString
	named, at := cmd.NamedLeaseID, sqldialect.Time(now)
	err = s.db.QueryRowContext(ctx, s.dialect.Bind(`UPDATE agents SET
		shared_since = CASE WHEN CAST(? AS TEXT) <> '' AND orphan_lease_id = CAST(? AS TEXT) AND shared_since IS NULL
			AND orphan_named_at > CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE shared_since END,
		orphan_named_at = CASE WHEN CAST(? AS TEXT) <> '' AND orphan_lease_id = CAST(? AS TEXT) THEN CAST(? AS TEXT)
			WHEN shared_since IS NOT NULL AND lease_expires_at < CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE orphan_named_at END,
		orphan_lease_id = CASE WHEN lease_id = CAST(? AS TEXT) THEN orphan_lease_id ELSE lease_id END,
		other_address = CASE WHEN lease_id = CAST(? AS TEXT) THEN other_address ELSE lease_address END,
		lease_address = ?,
		lease_id = ?, lease_expires_at = ?, last_seen_at = ?, client_cert = ?,
		agent_version = CASE WHEN ? = '' THEN agent_version ELSE ? END
		WHERE id = ? AND revoked_at IS NULL RETURNING shared_since`),
		named, named, sqldialect.Time(now.Add(-cmd.SharedWindow)), at, named, named, at, at, at, named,
		named, cmd.Address,
		leaseID, sqldialect.Time(expiresAt), at, clientCert, cmd.AgentVersion, cmd.AgentVersion, id).Scan(&shared)
	if err == nil {
		// Only after the renewal: the check must find the lease live.
		if back > 0 {
			if err := s.checkReconnected(ctx, id, now); err != nil {
				return err
			}
		}
		if shared.String == at {
			return s.recordShared(ctx, id, now)
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("renew agent lease: %w", err)
	}
	agent, err := s.GetAgent(ctx, id)
	if err != nil {
		return err
	}
	if agent.RevokedAt != nil {
		return resource.ErrAgentRevoked
	}
	return resource.ErrAgentNotFound
}
