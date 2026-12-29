package agents

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// passedOverLeases is how many passed-over leases an identity remembers. With
// that many and one more machines on one identity, renewing in a fixed order,
// each still names a lease that is remembered.
const passedOverLeases = 32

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
	var shared, marked sql.NullString
	var address, otherAddress string
	named, at := cmd.NamedLeaseID, sqldialect.Time(now)
	if strings.Contains(named, ",") {
		named = "" // never a lease ID, and it could match two in the list
	}
	// The list without the named lease: a lease counts once. It differs from
	// the list exactly when the renewal named a passed-over lease.
	const rest = `replace(orphan_lease_ids, ',' || CAST(? AS TEXT) || ',', ',')`
	// Every ID has the form of the new one, so this many characters are the
	// commas and IDs of the last passedOverLeases.
	keep := passedOverLeases*(len(leaseID)+1) + 1
	appended := `(CASE WHEN ` + rest + ` = '' THEN ',' ELSE ` + rest + ` END || lease_id || ',')`
	err = s.db.QueryRowContext(ctx, s.dialect.Bind(`UPDATE agents SET
		shared_since = CASE WHEN `+rest+` <> orphan_lease_ids AND shared_since IS NULL
			AND orphan_named_at > CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE shared_since END,
		orphan_named_at = CASE WHEN `+rest+` <> orphan_lease_ids THEN CAST(? AS TEXT)
			WHEN shared_since IS NOT NULL AND lease_expires_at < CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE orphan_named_at END,
		orphan_marked_at = CASE WHEN `+rest+` <> orphan_lease_ids THEN CAST(? AS TEXT) ELSE orphan_marked_at END,
		orphan_lease_ids = CASE WHEN lease_id = CAST(? AS TEXT) THEN orphan_lease_ids
			ELSE substr(`+appended+`, CASE WHEN length(`+appended+`) > `+strconv.Itoa(keep)+`
				THEN length(`+appended+`) - `+strconv.Itoa(keep-1)+` ELSE 1 END) END,
		other_address = CASE WHEN lease_id = CAST(? AS TEXT) THEN other_address ELSE lease_address END,
		lease_address = ?,
		lease_id = ?, lease_expires_at = ?, last_seen_at = ?, client_cert = ?,
		agent_version = CASE WHEN ? = '' THEN agent_version ELSE ? END
		WHERE id = ? AND revoked_at IS NULL RETURNING shared_since, orphan_marked_at, lease_address, other_address`),
		named, sqldialect.Time(now.Add(-cmd.SharedWindow)), at, named, at, at, at,
		named, at, // orphan_marked_at
		named, named, named, named, named, named, named, // orphan_lease_ids
		named, cmd.Address,
		leaseID, sqldialect.Time(expiresAt), at, clientCert, cmd.AgentVersion, cmd.AgentVersion, id).Scan(&shared, &marked, &address, &otherAddress)
	if err == nil {
		if marked.String == at && cmd.OnMark != nil {
			cmd.OnMark(address, otherAddress)
		}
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
