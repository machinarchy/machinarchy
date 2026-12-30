package agents

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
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

// rememberedRenewals is how many renewals, and requests that open a stream, an
// agent's row remembers, to ignore one that is sent again. A message is accepted
// for 2 minutes on both sides of the time it says, 4 minutes at most: 48
// renewals at the shortest heartbeat, and room for the streams of that time.
const rememberedRenewals = 128

// notTaken holds for a row that has not recorded the mark given to it; "" is
// never recorded.
const notTaken = `replace(renewal_ids, ',' || CAST(? AS TEXT) || ',', ',') = renewal_ids`

// takenMarks is renewal_ids with a mark added, the oldest trimmed off: every
// mark has 16 characters. It binds the mark three times.
func takenMarks() string {
	keep := rememberedRenewals*(16+1) + 1
	added := `(CASE WHEN renewal_ids = '' THEN ',' ELSE renewal_ids END || CAST(? AS TEXT) || ',')`
	return `substr(` + added + `, CASE WHEN length(` + added + `) > ` + strconv.Itoa(keep) + `
		THEN length(` + added + `) - ` + strconv.Itoa(keep-1) + ` ELSE 1 END)`
}

// TakeStreamOpen implements resource.AgentStore.
func (s *Store) TakeStreamOpen(ctx context.Context, id, requestID string) error {
	mark := renewalMark(requestID)
	result, err := s.db.ExecContext(ctx, s.dialect.Bind(`UPDATE agents SET renewal_ids = `+takenMarks()+`
		WHERE id = ? AND revoked_at IS NULL AND `+notTaken), mark, mark, mark, id, mark)
	if err != nil {
		return fmt.Errorf("take stream open: %w", err)
	}
	written, err := result.RowsAffected()
	if err != nil || written > 0 {
		return err
	}
	return s.whyNotTaken(ctx, id)
}

// whyNotTaken says why a write that asked for notTaken met no row.
func (s *Store) whyNotTaken(ctx context.Context, id string) error {
	agent, err := s.GetAgent(ctx, id)
	if err != nil {
		return err
	}
	if agent.RevokedAt != nil {
		return resource.ErrAgentRevoked
	}
	return resource.ErrRenewalRepeated
}

// renewalMark is what is kept of a request ID: of one length, without a comma,
// and "" for "", which is never taken for a repeat.
func renewalMark(requestID string) string {
	if requestID == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(requestID))
	return hex.EncodeToString(sum[:8])
}

// recordShared audits that two machines use one identity, and has the state
// of its Host looked at again. It is part of the renewal that found it.
func (s *Store) recordShared(ctx context.Context, tx *sql.Tx, id string, now time.Time) error {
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
}

// RenewAgentLease extends a live agent's lease.
func (s *Store) RenewAgentLease(ctx context.Context, cmd resource.RenewAgentLeaseCommand) error {
	id, leaseID, expiresAt, now, clientCert := cmd.AgentID, cmd.LeaseID, cmd.ExpiresAt, cmd.Now, cmd.ClientCert
	// The condition of both statements: this request was not taken before.
	mark := renewalMark(cmd.RequestID)
	const fresh = `replace(a.renewal_ids, ',' || CAST(? AS TEXT) || ',', ',') = a.renewal_ids`
	// A renewal after the lease ran out is a reconnect: the config assignments
	// of the bound Host are checked early (vision F5). It is recorded before the
	// renewal, so a failure leaves the lease expired and the retry records it.
	reconnect, err := s.db.ExecContext(ctx, s.dialect.Bind(`INSERT INTO config_host_events (host_id, workspace_id, occurred_at)
		SELECT b.host_id, b.workspace_id, CAST(? AS TEXT) FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
		WHERE a.id = ? AND a.revoked_at IS NULL AND a.lease_expires_at < ? AND `+fresh+`
		ON CONFLICT (host_id) DO UPDATE SET occurred_at = excluded.occurred_at`),
		sqldialect.Time(now), id, sqldialect.Time(now), mark)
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
	// the other, and one message at both is taken once.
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
	// One transaction: when the audit event of two machines cannot be written,
	// the state is not set either, and the next renewal finds them again.
	err = s.inTx(ctx, "agent lease renewal", func(ctx context.Context, tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx, s.dialect.Bind(`UPDATE agents SET
		renewal_ids = CASE WHEN CAST(? AS TEXT) = '' THEN renewal_ids ELSE `+takenMarks()+` END,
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
		WHERE id = ? AND revoked_at IS NULL AND `+notTaken+`
		RETURNING shared_since, orphan_marked_at, lease_address, other_address`),
			mark, mark, mark, mark, // renewal_ids
			named, sqldialect.Time(now.Add(-cmd.SharedWindow)), at, named, at, at, at,
			named, at, // orphan_marked_at
			named, named, named, named, named, named, named, // orphan_lease_ids
			named, cmd.Address,
			leaseID, sqldialect.Time(expiresAt), at, clientCert, cmd.AgentVersion, cmd.AgentVersion, id, mark).Scan(&shared, &marked, &address, &otherAddress); err != nil {
			return err
		}
		if shared.String == at {
			return s.recordShared(ctx, tx, id, now)
		}
		return nil
	})
	if err == nil {
		if marked.String == at && cmd.OnMark != nil {
			cmd.OnMark(address, otherAddress)
		}
		// Only after the renewal: the check must find the lease live.
		if back > 0 {
			return s.checkReconnected(ctx, id, now)
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("renew agent lease: %w", err)
	}
	return s.whyNotTaken(ctx, id)
}
