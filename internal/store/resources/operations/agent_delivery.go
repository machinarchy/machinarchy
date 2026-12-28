package operations

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/resources/core"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// AgentCommandChannel is the PostgreSQL channel that carries the ID of an
// agent with a newly queued command. It carries nothing else.
const AgentCommandChannel = "machinarchy_agent_commands"

const agentAckColumns = `ack_id, agent_id, agent_operation_id, state, attempts, next_attempt_at_ns,
	created_at_ns, expires_at_ns, sends, sent_at_ns, type, input`

// agentAckListColumns leaves out what a command carries. The lists need only
// which commands there are, so one that does not open holds up no other.
var agentAckListColumns = strings.Replace(agentAckColumns, ", input", ", ''", 1)

func scanResultAck(row interface{ Scan(...any) error }) (resource.AgentCommand, error) {
	var c resource.AgentCommand
	var state, input string
	var next, created, expires, sent int64
	if err := row.Scan(&c.CommandID, &c.AgentID, &c.AgentOperationID, &state, &c.Attempts, &next, &created, &expires,
		&c.Sends, &sent, &c.Type, &input); err != nil {
		return c, err
	}
	if input != "" {
		c.Input = []byte(input)
	}
	c.State = resource.AgentCommandState(state)
	c.NextAttemptAt, c.CreatedAt, c.ExpiresAt = time.Unix(0, next).UTC(), time.Unix(0, created).UTC(), time.Unix(0, expires).UTC()
	if sent > 0 {
		c.SentAt = time.Unix(0, sent).UTC()
	}
	return c, nil
}

// agentInputAAD binds what a command carries to its row.
func agentInputAAD(c resource.AgentCommand) string {
	return dataAAD(core.ColumnAgentInput, 0, c.AgentID, c.CommandID)
}

// openInput opens what a command without an Operation carries. A command that
// does not open comes back without it, beside the error: the caller needs its
// expiry to pause that agent.
func (s *Store) openInput(ctx context.Context, c resource.AgentCommand) (resource.AgentCommand, error) {
	if len(c.Input) == 0 {
		return c, nil
	}
	input, err := s.cipher.Open(ctx, string(c.Input), agentInputAAD(c))
	if err != nil {
		c.Input = nil
		return c, fmt.Errorf("open agent command: %w", err)
	}
	c.Input = input
	return c, nil
}

// agentQueue names the table and ID column that hold a command's row.
func agentQueue(t resource.AgentCommandType) (table, id string) {
	if t.Standalone() {
		return "agent_result_acks", "ack_id"
	}
	return "operation_agent_commands", "command_id"
}

// after returns now, or just after earlier when the clock that wrote earlier
// is ahead: a cancel must never be ordered before its request.
func after(now, earlier time.Time) time.Time {
	if now.After(earlier) {
		return now
	}
	return earlier.Add(time.Nanosecond)
}

// notifyAgentQueued wakes other replicas when tx commits. SQLite has one
// control manager, which agentQueued reaches.
func (s *Store) notifyAgentQueued(ctx context.Context, tx *sql.Tx, agentID string) error {
	if s.dialect != sqldialect.PostgreSQL {
		return nil
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_notify($1, $2)`, AgentCommandChannel, agentID); err != nil {
		return fmt.Errorf("notify agent command: %w", err)
	}
	return nil
}

// agentQueued tells this process about a committed command.
func (s *Store) agentQueued(agentID string) {
	if f := s.onAgentQueued.Load(); f != nil {
		(*f)(agentID)
	}
}

// OnAgentCommandQueued implements resource.AgentDeliveryRepository.
func (s *Store) OnAgentCommandQueued(f func(agentID string)) { s.onAgentQueued.Store(&f) }

// AddResultAck implements resource.AgentDeliveryRepository.
func (s *Store) AddResultAck(ctx context.Context, c resource.AgentCommand) error {
	if c.CommandID == "" || c.AgentID == "" || c.AgentOperationID == "" || c.Type != resource.AgentCommandResultAck || c.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: a complete result acknowledgement is required", resource.ErrInvalidResource)
	}
	if err := s.inTx(ctx, "result acknowledgement", func(ctx context.Context, tx *sql.Tx) error {
		return s.queueStandalone(ctx, tx, c)
	}); err != nil {
		return err
	}
	s.agentQueued(c.AgentID)
	return nil
}

// queueStandalone adds a command without an Operation to its agent's queue.
// The caller calls agentQueued after the commit.
func (s *Store) queueStandalone(ctx context.Context, tx *sql.Tx, c resource.AgentCommand) error {
	// A signed catalog holds the text of a Configuration.
	input := ""
	if len(c.Input) > 0 {
		var err error
		if input, err = s.cipher.Seal(ctx, c.Input, agentInputAAD(c)); err != nil {
			return fmt.Errorf("encrypt agent command: %w", err)
		}
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO agent_result_acks (`+agentAckColumns+`)
		VALUES (?, ?, ?, ?, 0, ?, ?, ?, 0, 0, ?, ?)`), c.CommandID, c.AgentID, c.AgentOperationID, string(resource.AgentCommandPending),
		c.CreatedAt.UnixNano(), c.CreatedAt.UnixNano(), c.ExpiresAt.UnixNano(), string(c.Type), input); err != nil {
		return fmt.Errorf("queue agent command: %w", err)
	}
	return s.notifyAgentQueued(ctx, tx, c.AgentID)
}

// GetQueuedAgentCommand implements resource.AgentDeliveryRepository.
func (s *Store) GetQueuedAgentCommand(ctx context.Context, agentID, id string) (resource.AgentCommand, error) {
	c, err := scanAgentCommand(s.db.QueryRowContext(ctx, s.bind(`SELECT `+agentCommandColumns+` FROM operation_agent_commands
		WHERE command_id = ? AND agent_id = ? AND state IN (?, ?)`), id, agentID,
		string(resource.AgentCommandPending), string(resource.AgentCommandPublished)))
	if errors.Is(err, sql.ErrNoRows) {
		c, err = scanResultAck(s.db.QueryRowContext(ctx, s.bind(`SELECT `+agentAckColumns+` FROM agent_result_acks
			WHERE ack_id = ? AND agent_id = ?`), id, agentID))
		if err == nil {
			return s.openInput(ctx, c)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return resource.AgentCommand{}, resource.ErrAgentCommandNotFound
	}
	if err != nil {
		return resource.AgentCommand{}, fmt.Errorf("read queued agent command: %w", err)
	}
	return c, nil
}

// GetAgentCommand implements resource.AgentDeliveryRepository.
func (s *Store) GetAgentCommand(ctx context.Context, agentID, commandID string) (resource.AgentCommand, error) {
	c, err := scanAgentCommand(s.db.QueryRowContext(ctx, s.bind(`SELECT `+agentCommandColumns+` FROM operation_agent_commands
		WHERE command_id = ? AND agent_id = ? AND type = ?`), commandID, agentID, string(resource.AgentCommandRequest)))
	if errors.Is(err, sql.ErrNoRows) {
		return resource.AgentCommand{}, resource.ErrAgentCommandNotFound
	}
	if err != nil {
		return resource.AgentCommand{}, fmt.Errorf("read agent command: %w", err)
	}
	return c, nil
}

// RecordAgentSend implements resource.AgentDeliveryRepository.
func (s *Store) RecordAgentSend(ctx context.Context, c resource.AgentCommand, now time.Time) (bool, error) {
	table, id := agentQueue(c.Type)
	// #nosec G202 -- table and column are constants chosen by agentQueue.
	return s.changed(ctx, `UPDATE `+table+` SET sends = sends + 1, sent_at_ns = ?
		WHERE `+id+` = ? AND agent_id = ? AND state IN (?, ?) AND expires_at_ns > ? AND sends < ?`,
		now.UnixNano(), c.CommandID, c.AgentID, string(resource.AgentCommandPending), string(resource.AgentCommandPublished),
		now.UnixNano(), resource.MaxAgentSends)
}

// MarkAgentCommandDelivered implements resource.AgentDeliveryRepository.
func (s *Store) MarkAgentCommandDelivered(ctx context.Context, c resource.AgentCommand, now time.Time) error {
	if c.Type.Standalone() {
		if c.Type != resource.AgentCommandResultAck {
			if _, err := s.changed(ctx, `UPDATE config_catalogs SET command_delivered = 1 WHERE operation_id = ? AND agent_id = ?`,
				c.AgentOperationID, c.AgentID); err != nil {
				return err
			}
		}
		_, err := s.changed(ctx, `DELETE FROM agent_result_acks WHERE ack_id = ? AND agent_id = ?`, c.CommandID, c.AgentID)
		return err
	}
	_, err := s.changed(ctx, `UPDATE operation_agent_commands SET state = ?, delivered_at_ns = ?
		WHERE command_id = ? AND agent_id = ? AND state IN (?, ?)`, string(resource.AgentCommandDelivered), now.UnixNano(),
		c.CommandID, c.AgentID, string(resource.AgentCommandPending), string(resource.AgentCommandPublished))
	return err
}

func (s *Store) changed(ctx context.Context, query string, args ...any) (bool, error) {
	updated, err := s.db.ExecContext(ctx, s.bind(query), args...)
	if err != nil {
		return false, fmt.Errorf("update agent command: %w", err)
	}
	n, err := updated.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("update agent command: %w", err)
	}
	return n > 0, nil
}

// claimLockClass namespaces the advisory lock for claiming an agent's next
// command ("CM").
const claimLockClass = 0x434d

// ClaimNextAgentCommand implements resource.AgentDeliveryRepository. The next
// command is not always the oldest, so a claim on any pending command of the
// agent stops the queue. The lock makes that check and the claim one step: two
// replicas may see different next commands.
func (s *Store) ClaimNextAgentCommand(ctx context.Context, agentID, replica string, now, until time.Time) (string, bool, error) {
	id, err := txn.Value(ctx, s.db, s.logger, "agent command claim", func(ctx context.Context, tx *sql.Tx) (string, error) {
		if s.dialect == sqldialect.PostgreSQL {
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, hashtext($2))`, claimLockClass, agentID); err != nil {
				return "", fmt.Errorf("lock agent command claim: %w", err)
			}
		}
		// A delivered or settled row keeps its claim_until, so only pending rows count.
		pending, at := string(resource.AgentCommandPending), now.UnixNano()
		var claims int
		if err := tx.QueryRowContext(ctx, s.bind(`SELECT
			(SELECT count(*) FROM operation_agent_commands WHERE agent_id = ? AND state = ? AND claim_until_ns > ?)
			+ (SELECT count(*) FROM agent_result_acks WHERE agent_id = ? AND state = ? AND claim_until_ns > ?)`),
			agentID, pending, at, agentID, pending, at).Scan(&claims); err != nil {
			return "", fmt.Errorf("find claimed agent command: %w", err)
		}
		if claims > 0 {
			return "", nil
		}
		// Cancels first, the one with the fewest sends before the others, but none
		// while its own request is pending. An expired request counts until it is
		// settled: another replica's clock may still allow sending it.
		var id, kind string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT id, kind FROM (
			SELECT command_id AS id, type AS kind, created_at_ns, CASE WHEN type = ? THEN 0 ELSE 1 END AS place,
				CASE WHEN type = ? THEN sends ELSE 0 END AS turn FROM operation_agent_commands c
				WHERE agent_id = ? AND state = ? AND expires_at_ns > ? AND (type <> ? OR NOT EXISTS (
					SELECT 1 FROM operation_agent_commands r WHERE r.agent_operation_id = c.agent_operation_id
						AND r.type = ? AND r.state = ?))
			UNION ALL
			SELECT ack_id AS id, type AS kind, created_at_ns, 1 AS place, 0 AS turn FROM agent_result_acks
				WHERE agent_id = ? AND state = ? AND expires_at_ns > ?
		) AS queue ORDER BY place, turn, created_at_ns, id LIMIT 1`),
			string(resource.AgentCommandCancel), string(resource.AgentCommandCancel), agentID, pending, at, string(resource.AgentCommandCancel),
			string(resource.AgentCommandRequest), pending, agentID, pending, at).Scan(&id, &kind)
		if errors.Is(err, sql.ErrNoRows) {
			return "", nil
		}
		if err != nil {
			return "", fmt.Errorf("find next agent command: %w", err)
		}
		table, column := agentQueue(resource.AgentCommandType(kind))
		// #nosec G202 -- table and column are constants chosen by agentQueue.
		updated, err := tx.ExecContext(ctx, s.bind(`UPDATE `+table+` SET claimed_by = ?, claim_until_ns = ?
		WHERE `+column+` = ? AND state = ?`), replica, until.UnixNano(), id, pending)
		if err != nil {
			return "", fmt.Errorf("claim agent command: %w", err)
		}
		if n, err := updated.RowsAffected(); err != nil || n == 0 { // delivered or settled meanwhile
			return "", err
		}
		return id, nil
	})
	return id, id != "", err
}

// ReleaseAgentClaim implements resource.AgentDeliveryRepository.
func (s *Store) ReleaseAgentClaim(ctx context.Context, id, replica string) error {
	for _, query := range []string{
		`UPDATE operation_agent_commands SET claim_until_ns = 0 WHERE command_id = ? AND claimed_by = ?`,
		`UPDATE agent_result_acks SET claim_until_ns = 0 WHERE ack_id = ? AND claimed_by = ?`,
	} {
		released, err := s.changed(ctx, query, id, replica)
		if err != nil || released {
			return err
		}
	}
	return nil
}

// AgentsWithQueuedCommands implements resource.AgentDeliveryRepository.
func (s *Store) AgentsWithQueuedCommands(ctx context.Context, agentIDs []string, now time.Time) ([]string, error) {
	if len(agentIDs) == 0 {
		return nil, nil
	}
	// PostgreSQL takes one array parameter, SQLite a placeholder each.
	match, ids := "= ANY(?)", []any{agentIDs}
	if s.dialect != sqldialect.PostgreSQL {
		match = "IN (?" + strings.Repeat(", ?", len(agentIDs)-1) + ")"
		ids = ids[:0]
		for _, id := range agentIDs {
			ids = append(ids, id)
		}
	}
	var args []any
	for range 2 {
		args = append(args, ids...)
		args = append(args, string(resource.AgentCommandPending), now.UnixNano())
	}
	// #nosec G202 -- match holds only placeholders.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT agent_id FROM operation_agent_commands
		WHERE agent_id `+match+` AND state = ? AND expires_at_ns > ?
		UNION SELECT agent_id FROM agent_result_acks
		WHERE agent_id `+match+` AND state = ? AND expires_at_ns > ?`), args...)
	if err != nil {
		return nil, fmt.Errorf("list agents with queued commands: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list agents with queued commands") }()
	var out []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan agent ID: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// ListDueAgentCommands implements resource.AgentDeliveryRepository. Commands
// and acknowledgements come in creation order, and a row waiting for a retry
// holds back the agent's later ones, so the agent's queue keeps its order.
func (s *Store) ListDueAgentCommands(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	const unblocked = ` AND NOT EXISTS (SELECT 1 FROM operation_agent_commands x WHERE x.agent_id = q.agent_id AND x.state = ?
			AND x.next_attempt_at_ns > ? AND x.expires_at_ns > ? AND x.created_at_ns < q.created_at_ns)
		AND NOT EXISTS (SELECT 1 FROM agent_result_acks y WHERE y.agent_id = q.agent_id AND y.state = ?
			AND y.next_attempt_at_ns > ? AND y.expires_at_ns > ? AND y.created_at_ns < q.created_at_ns)`
	pending, at := string(resource.AgentCommandPending), now.UnixNano()
	args := []any{pending, at, at, pending, at, at, pending, at, at, limit}
	commands, err := s.listAgentCommands(ctx, `SELECT `+agentCommandColumns+` FROM operation_agent_commands q
		WHERE state = ? AND next_attempt_at_ns <= ? AND expires_at_ns > ?`+unblocked+`
		ORDER BY created_at_ns, command_id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	acks, err := s.listResultAcks(ctx, `SELECT `+agentAckListColumns+` FROM agent_result_acks q
		WHERE state = ? AND next_attempt_at_ns <= ? AND expires_at_ns > ?`+unblocked+`
		ORDER BY created_at_ns, ack_id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	due := slices.Concat(commands, acks)
	slices.SortStableFunc(due, func(a, b resource.AgentCommand) int { return a.CreatedAt.Compare(b.CreatedAt) })
	return due, nil
}

func (s *Store) listResultAcks(ctx context.Context, query string, args ...any) ([]resource.AgentCommand, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list result acknowledgements: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list result acknowledgements") }()
	var acks []resource.AgentCommand
	for rows.Next() {
		c, err := scanResultAck(rows)
		if err != nil {
			return nil, fmt.Errorf("scan result acknowledgement: %w", err)
		}
		acks = append(acks, c)
	}
	return acks, rows.Err()
}

// MarkAgentCommandPublished implements resource.AgentDeliveryRepository.
func (s *Store) MarkAgentCommandPublished(ctx context.Context, c resource.AgentCommand, now time.Time) error {
	if c.Type.Standalone() {
		return s.updateAgentCommand(ctx, `UPDATE agent_result_acks SET state = ?, attempts = attempts + 1
			WHERE ack_id = ? AND state = ?`, string(resource.AgentCommandPublished), c.CommandID, string(resource.AgentCommandPending))
	}
	return s.updateAgentCommand(ctx, `UPDATE operation_agent_commands SET state = ?, attempts = attempts + 1, published_at_ns = ?
		WHERE command_id = ? AND state = ?`, string(resource.AgentCommandPublished), now.UnixNano(), c.CommandID, string(resource.AgentCommandPending))
}

// RetryAgentCommand implements resource.AgentDeliveryRepository.
func (s *Store) RetryAgentCommand(ctx context.Context, c resource.AgentCommand, next time.Time) error {
	table, id := agentQueue(c.Type)
	// #nosec G202 -- table and column are constants chosen by agentQueue.
	return s.updateAgentCommand(ctx, `UPDATE `+table+` SET attempts = attempts + 1, next_attempt_at_ns = ?
		WHERE `+id+` = ? AND state = ?`, next.UnixNano(), c.CommandID, string(resource.AgentCommandPending))
}

func (s *Store) updateAgentCommand(ctx context.Context, query string, args ...any) error {
	changed, err := s.changed(ctx, query, args...)
	if err == nil && !changed {
		return resource.ErrAgentCommandNotFound
	}
	return err
}

// ListUnsettledAgentCommands implements resource.CapabilityRepository.
func (s *Store) ListUnsettledAgentCommands(ctx context.Context, now time.Time, limit int) ([]resource.AgentCommand, error) {
	unanswered := now.Add(-resource.AgentAckTimeout).UnixNano()
	commands, err := s.listAgentCommands(ctx, `SELECT `+prefixed("c.", agentCommandColumns)+` FROM operation_agent_commands c
		WHERE c.state IN (?, ?) AND (c.expires_at_ns <= ?
			OR (c.sends >= ? AND c.sent_at_ns <= ?)
			OR (c.type = ? AND c.binding_ns <> 0 AND NOT EXISTS (SELECT 1 FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
				WHERE b.workspace_id = c.workspace_id AND b.host_id = c.host_id AND b.agent_id = c.agent_id
				AND b.bound_at_ns = c.binding_ns AND a.revoked_at IS NULL)))
		ORDER BY c.created_at_ns, c.command_id LIMIT ?`,
		string(resource.AgentCommandPending), string(resource.AgentCommandPublished), now.UnixNano(),
		resource.MaxAgentSends, unanswered, string(resource.AgentCommandRequest), limit)
	if err != nil {
		return nil, err
	}
	acks, err := s.listResultAcks(ctx, `SELECT `+agentAckListColumns+` FROM agent_result_acks
		WHERE expires_at_ns <= ? OR (sends >= ? AND sent_at_ns <= ?)
			OR (type = ? AND NOT EXISTS (`+awaitedInstall+`
				AND k.operation_id = agent_result_acks.agent_operation_id AND k.agent_id = agent_result_acks.agent_id))
		ORDER BY created_at_ns, ack_id LIMIT ?`,
		now.UnixNano(), resource.MaxAgentSends, unanswered, string(resource.AgentCommandCatalogInstall), limit)
	if err != nil {
		return nil, err
	}
	return append(commands, acks...), nil
}

// SettleAgentCommand implements resource.CapabilityRepository.
func (s *Store) SettleAgentCommand(ctx context.Context, c resource.AgentCommand, state resource.AgentCommandState) (bool, error) {
	if c.Type.Standalone() {
		return s.changed(ctx, `DELETE FROM agent_result_acks WHERE ack_id = ? AND sends = ?`, c.CommandID, c.Sends)
	}
	if state != resource.AgentCommandExpired && state != resource.AgentCommandUndeliverable {
		return false, fmt.Errorf("%w: %q does not settle a command", resource.ErrInvalidResource, state)
	}
	return s.changed(ctx, `UPDATE operation_agent_commands SET state = ? WHERE command_id = ? AND state IN (?, ?) AND sends = ?`,
		string(state), c.CommandID, string(resource.AgentCommandPending), string(resource.AgentCommandPublished), c.Sends)
}

// AgentQueueStats implements resource.AgentDeliveryRepository.
func (s *Store) AgentQueueStats(ctx context.Context, now time.Time) (commands, acks resource.AgentQueueStats, err error) {
	for table, stats := range map[string]*resource.AgentQueueStats{"operation_agent_commands": &commands, "agent_result_acks": &acks} {
		var oldest sql.NullInt64
		// #nosec G202 -- table is one of two constants.
		if err = s.db.QueryRowContext(ctx, s.bind(`SELECT count(*), min(CASE WHEN a.lease_expires_at > ? AND a.revoked_at IS NULL
				THEN q.created_at_ns END)
			FROM `+table+` q LEFT JOIN agents a ON a.id = q.agent_id WHERE q.state IN (?, ?)`),
			sqldialect.Time(now), string(resource.AgentCommandPending), string(resource.AgentCommandPublished)).
			Scan(&stats.Queued, &oldest); err != nil {
			return commands, acks, fmt.Errorf("read agent queue statistics: %w", err)
		}
		if oldest.Valid {
			stats.Oldest = max(now.Sub(time.Unix(0, oldest.Int64)), 0)
		}
	}
	return commands, acks, nil
}

// deliveryLock serializes replica registration on PostgreSQL.
const deliveryLock = 0x6d61636864656c76

// RegisterDeliveryReplica implements resource.AgentDeliveryRepository.
func (s *Store) RegisterDeliveryReplica(ctx context.Context, replica, engine string, now, liveSince time.Time) error {
	return s.inTx(ctx, "delivery registration", func(ctx context.Context, tx *sql.Tx) error {
		if s.dialect == sqldialect.PostgreSQL {
			// Two replicas starting together must see each other.
			if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, int64(deliveryLock)); err != nil {
				return fmt.Errorf("lock delivery registration: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.bind(`DELETE FROM agent_delivery_replicas WHERE heartbeat_ns < ?`), liveSince.UnixNano()); err != nil {
			return fmt.Errorf("forget stopped delivery replicas: %w", err)
		}
		var other string
		err := tx.QueryRowContext(ctx, s.bind(`SELECT engine FROM agent_delivery_replicas WHERE replica_id <> ? AND engine <> ? LIMIT 1`),
			replica, engine).Scan(&other)
		switch {
		case err == nil:
			return fmt.Errorf("%w: it uses %q, this one %q", resource.ErrDeliveryEngineMismatch, strings.TrimSpace(other), engine)
		case !errors.Is(err, sql.ErrNoRows):
			return fmt.Errorf("read delivery replicas: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO agent_delivery_replicas (replica_id, engine, heartbeat_ns) VALUES (?, ?, ?)
		ON CONFLICT (replica_id) DO UPDATE SET engine = excluded.engine, heartbeat_ns = excluded.heartbeat_ns`),
			replica, engine, now.UnixNano()); err != nil {
			return fmt.Errorf("record delivery replica: %w", err)
		}
		return nil
	})
}

// RemoveDeliveryReplica implements resource.AgentDeliveryRepository.
func (s *Store) RemoveDeliveryReplica(ctx context.Context, replica string) error {
	_, err := s.changed(ctx, `DELETE FROM agent_delivery_replicas WHERE replica_id = ?`, replica)
	return err
}
