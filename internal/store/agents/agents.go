// Package agents persists enrolled host agents for both SQL dialects.
package agents

import (
	"context"
	"crypto/ed25519"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/eventing"
	"github.com/machinarchy/machinarchy/internal/store/resources"
	"github.com/machinarchy/machinarchy/internal/store/resources/hosts"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// Store implements resource.AgentStore.
type Store struct {
	db      *sql.DB
	dialect sqldialect.Dialect
	audit   txn.AuditAppender
	logger  *slog.Logger
}

var _ resource.AgentStore = (*Store)(nil)

// New creates a Store.
func New(db *sql.DB, dialect sqldialect.Dialect, audit txn.AuditAppender, logger *slog.Logger) (*Store, error) {
	if db == nil || !dialect.Valid() || audit == nil {
		return nil, errors.New("agent store requires a database, a supported dialect and an audit appender")
	}
	if logger == nil {
		logger = slog.Default()
	}
	return &Store{db: db, dialect: dialect, audit: txn.AuditLast(audit), logger: logger}, nil
}

func (s *Store) inTx(ctx context.Context, what string, write func(context.Context, *sql.Tx) error) error {
	return txn.Run(ctx, s.db, s.logger, what, write)
}

const agentColumns = `id, public_key, hostname, agent_version, os, architecture, capabilities,
	lease_id, lease_expires_at, registered_at, last_seen_at, revoked_at, client_cert, shared_since, lease_address, other_address, shared_enrollment`

// scanAgent reads agentColumns and then more.
func scanAgent(row interface{ Scan(...any) error }, more ...any) (*resource.Agent, error) {
	var agent resource.Agent
	var key, capabilities, leaseExpires, registered, lastSeen string
	var revoked, shared sql.NullString
	if err := row.Scan(append([]any{&agent.ID, &key, &agent.Hostname, &agent.AgentVersion, &agent.OS, &agent.Architecture,
		&capabilities, &agent.LeaseID, &leaseExpires, &registered, &lastSeen, &revoked, &agent.ClientCert, &shared, &agent.Address, &agent.OtherAddress, &agent.SharedEnrollment}, more...)...); err != nil {
		return nil, err
	}
	raw, err := base64.StdEncoding.DecodeString(key)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("stored agent %s has an invalid public key", agent.ID)
	}
	agent.PublicKey = ed25519.PublicKey(raw)
	if err := json.Unmarshal([]byte(capabilities), &agent.Capabilities); err != nil {
		return nil, fmt.Errorf("decode agent capabilities: %w", err)
	}
	for target, text := range map[*time.Time]string{&agent.LeaseExpiresAt: leaseExpires, &agent.RegisteredAt: registered, &agent.LastSeenAt: lastSeen} {
		if *target, err = sqldialect.ParseTime(text); err != nil {
			return nil, err
		}
	}
	if agent.RevokedAt, err = sqldialect.ParseNullTime(revoked); err != nil {
		return nil, err
	}
	if agent.SharedSince, err = sqldialect.ParseNullTime(shared); err != nil {
		return nil, err
	}
	if agent.SharedSince == nil {
		agent.OtherAddress = ""
	}
	return &agent, nil
}

// RegisterAgent implements resource.AgentStore: agents are found by public key,
// a retry of the same request needs no new enrolment, and anything else
// consumes the enrolment in the same transaction as the registration.
func (s *Store) RegisterAgent(ctx context.Context, agent resource.Agent, requestID string, enrollment resource.Enrollment) (resource.Agent, error) {
	capabilities, err := json.Marshal(agent.Capabilities)
	if err != nil {
		return resource.Agent{}, err
	}
	return txn.Value(ctx, s.db, s.logger, "agent registration", func(ctx context.Context, tx *sql.Tx) (resource.Agent, error) {
		return s.registerAgent(ctx, tx, agent, string(capabilities), requestID, enrollment)
	})
}

func (s *Store) registerAgent(ctx context.Context, tx *sql.Tx, agent resource.Agent, capabilities, requestID string, enrollment resource.Enrollment) (resource.Agent, error) {
	publicKey := base64.StdEncoding.EncodeToString(agent.PublicKey)
	var existingID, existingRequest, existingHostname string
	var revoked sql.NullString
	err := tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT id, request_id, hostname, revoked_at FROM agents WHERE public_key = ?`), publicKey).
		Scan(&existingID, &existingRequest, &existingHostname, &revoked)
	switch {
	case err == nil && revoked.Valid:
		return resource.Agent{}, resource.ErrAgentRevoked // a revoked key is never re-admitted
	case err == nil && existingRequest == requestID:
		existing, err := scanAgent(tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+agentColumns+` FROM agents WHERE id = ?`), existingID))
		if err != nil {
			return resource.Agent{}, fmt.Errorf("read agent registration: %w", err)
		}
		if existing.BoundHostID, err = s.boundHostID(ctx, tx, existingID); err != nil {
			return resource.Agent{}, err
		}
		return *existing, nil // a retried request
	case err == nil:
		// A known key enrolling again (an agent that lost its identity) must
		// present a valid enrolment like a new one.
		consumed, err := s.consumeEnrollment(ctx, tx, enrollment, requestID, existingID, agent.RegisteredAt)
		if err != nil {
			return resource.Agent{}, err
		}
		// An upgraded or moved agent enrols again: keep what it says now, and
		// the request ID, so a lost answer can be retried with the same token.
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agents SET request_id = ?, hostname = ?, agent_version = ?, os = ?,
			architecture = ?, capabilities = ?, shared_enrollment = ? WHERE id = ? AND revoked_at IS NULL`),
			requestID, agent.Hostname, agent.AgentVersion, agent.OS, agent.Architecture, capabilities, enrollment.Shared, existingID); err != nil {
			return resource.Agent{}, fmt.Errorf("update re-enrolled agent: %w", err)
		}
		if err := s.bindHost(ctx, tx, consumed, existingID, agent.RegisteredAt); err != nil {
			return resource.Agent{}, err
		}
		if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, Action: domain.AuditAgentReEnrolled,
			TargetType: domain.AuditTargetAgent, TargetID: existingID,
			Details: mergeDetails(map[string]string{"hostname": agent.Hostname, "previous_hostname": existingHostname,
				"agent_version": agent.AgentVersion}, consumed.details)}); err != nil {
			return resource.Agent{}, err
		}
		existing, err := scanAgent(tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+agentColumns+` FROM agents WHERE id = ?`), existingID))
		if err != nil {
			return resource.Agent{}, fmt.Errorf("read agent registration: %w", err)
		}
		if existing.BoundHostID, err = s.boundHostID(ctx, tx, existingID); err != nil {
			return resource.Agent{}, err
		}
		return *existing, nil
	case !errors.Is(err, sql.ErrNoRows):
		return resource.Agent{}, fmt.Errorf("read agent registration: %w", err)
	}
	consumed, err := s.consumeEnrollment(ctx, tx, enrollment, requestID, agent.ID, agent.RegisteredAt)
	if err != nil {
		return resource.Agent{}, err
	}
	_, err = tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO agents (id, workspace_id, request_id, public_key, hostname,
		agent_version, os, architecture, capabilities, lease_id, lease_expires_at, registered_at, last_seen_at, client_cert, lease_address, shared_enrollment)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		agent.ID, domain.DefaultWorkspaceID, requestID, publicKey, agent.Hostname,
		agent.AgentVersion, agent.OS, agent.Architecture, capabilities, agent.LeaseID, sqldialect.Time(agent.LeaseExpiresAt),
		sqldialect.Time(agent.RegisteredAt), sqldialect.Time(agent.LastSeenAt), agent.ClientCert, agent.Address, enrollment.Shared)
	if err != nil {
		return resource.Agent{}, fmt.Errorf("insert agent: %w", err)
	}
	if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, Action: domain.AuditAgentRegistered,
		TargetType: domain.AuditTargetAgent, TargetID: agent.ID,
		Details: mergeDetails(map[string]string{"hostname": agent.Hostname, "agent_version": agent.AgentVersion}, consumed.details)}); err != nil {
		return resource.Agent{}, err
	}
	if err := s.bindHost(ctx, tx, consumed, agent.ID, agent.RegisteredAt); err != nil {
		return resource.Agent{}, err
	}
	if agent.BoundHostID, err = s.boundHostID(ctx, tx, agent.ID); err != nil {
		return resource.Agent{}, err
	}
	return agent, nil
}

// boundHostID returns the managed Host the agent is bound to, "" when none.
func (s *Store) boundHostID(ctx context.Context, tx *sql.Tx, agentID string) (string, error) {
	var hostID string
	err := tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT host_id FROM agent_host_bindings WHERE agent_id = ?`), agentID).Scan(&hostID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read agent host binding: %w", err)
	}
	return hostID, nil
}

// GetAgent returns one agent.
func (s *Store) GetAgent(ctx context.Context, id string) (*resource.Agent, error) {
	agent, err := scanAgent(s.db.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+agentColumns+` FROM agents WHERE id = ?`), id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrAgentNotFound
	}
	return agent, err
}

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
	if _, err := s.db.ExecContext(ctx, s.dialect.Bind(`INSERT INTO config_host_events (host_id, workspace_id, occurred_at)
		SELECT b.host_id, b.workspace_id, CAST(? AS TEXT) FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id
		WHERE a.id = ? AND a.revoked_at IS NULL AND a.lease_expires_at < ?
		ON CONFLICT (host_id) DO UPDATE SET occurred_at = excluded.occurred_at`),
		sqldialect.Time(now), id, sqldialect.Time(now)); err != nil {
		return fmt.Errorf("record agent reconnect: %w", err)
	}
	// Every expression reads the row as it was before the update, so two
	// renewals at the same moment, on two replicas too, are judged one after
	// the other.
	var shared sql.NullString
	named, at := cmd.NamedLeaseID, sqldialect.Time(now)
	err := s.db.QueryRowContext(ctx, s.dialect.Bind(`UPDATE agents SET
		shared_since = CASE WHEN CAST(? AS TEXT) <> '' AND orphan_lease_id = CAST(? AS TEXT) AND shared_since IS NULL
			AND orphan_named_at > CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE shared_since END,
		orphan_named_at = CASE WHEN CAST(? AS TEXT) <> '' AND orphan_lease_id = CAST(? AS TEXT) THEN CAST(? AS TEXT) ELSE orphan_named_at END,
		orphan_lease_id = CASE WHEN lease_id = CAST(? AS TEXT) THEN orphan_lease_id ELSE lease_id END,
		other_address = CASE WHEN lease_id = CAST(? AS TEXT) THEN other_address ELSE lease_address END,
		lease_address = ?,
		lease_id = ?, lease_expires_at = ?, last_seen_at = ?, client_cert = ?,
		agent_version = CASE WHEN ? = '' THEN agent_version ELSE ? END
		WHERE id = ? AND revoked_at IS NULL RETURNING shared_since`),
		named, named, sqldialect.Time(now.Add(-cmd.SharedWindow)), at, named, named, at, named,
		named, cmd.Address,
		leaseID, sqldialect.Time(expiresAt), at, clientCert, cmd.AgentVersion, cmd.AgentVersion, id).Scan(&shared)
	if err == nil {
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

// ListAgents implements resource.AgentStore.
func (s *Store) ListAgents(ctx context.Context, cursor string, limit int) ([]resource.Agent, string, error) {
	limit = resource.PageLimit(limit)
	where, args := `workspace_id = ?`, []any{domain.DefaultWorkspaceID}
	if cursor != "" {
		at, id, err := resource.ParseTimeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		where, args = where+` AND (registered_at > ? OR (registered_at = ? AND id > ?))`, append(args, at, at, string(id))
	}
	// #nosec G202 -- agentColumns and where are constants; values are bound.
	rows, err := s.db.QueryContext(ctx, s.dialect.Bind(`SELECT `+agentColumns+`,
		COALESCE((SELECT b.host_id FROM agent_host_bindings b WHERE b.agent_id = agents.id), '')
		FROM agents WHERE `+where+` ORDER BY registered_at, id LIMIT ?`), append(args, limit+1)...)
	if err != nil {
		return nil, "", fmt.Errorf("list agents: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list agents") }()
	agents, err := collect(rows, func(row interface{ Scan(...any) error }) (*resource.Agent, error) {
		var host string
		agent, err := scanAgent(row, &host)
		if err != nil {
			return nil, err
		}
		agent.BoundHostID = host
		return agent, nil
	})
	agents, next := cutPage(agents, limit, func(a resource.Agent) string {
		return resource.OperationCursor(sqldialect.Time(a.RegisteredAt), resource.ID(a.ID))
	})
	return agents, next, err
}

// cutPage drops the row read beyond limit and returns the cursor of the last
// one kept when there was such a row.
func cutPage[T any](items []T, limit int, cursor func(T) string) ([]T, string) {
	if len(items) <= limit {
		return items, ""
	}
	return items[:limit], cursor(items[limit-1])
}

// collect scans every row with scan.
func collect[T any](rows *sql.Rows, scan func(interface{ Scan(...any) error }) (*T, error)) ([]T, error) {
	out := make([]T, 0)
	for rows.Next() {
		item, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *item)
	}
	return out, rows.Err()
}

// RevokeAgent stops an agent's lease renewals and command delivery.
func (s *Store) RevokeAgent(ctx context.Context, id string, now time.Time) error {
	return s.inTx(ctx, "agent revocation", func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agents SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`), sqldialect.Time(now), id)
		if err != nil {
			return fmt.Errorf("revoke agent: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrAgentNotFound); err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, s.dialect.Bind(`SELECT host_id FROM agent_host_bindings WHERE agent_id = ?`), id)
		if err != nil {
			return fmt.Errorf("read the revoked agent's hosts: %w", err)
		}
		var hosts []string
		for rows.Next() {
			var host string
			if err := rows.Scan(&host); err != nil {
				_ = rows.Close() //nolint:sqlclosecheck // closed early: the next statement needs the connection
				return fmt.Errorf("read the revoked agent's hosts: %w", err)
			}
			hosts = append(hosts, host)
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return fmt.Errorf("read the revoked agent's hosts: %w", err)
		}
		for _, host := range hosts {
			if err := s.queueHostReconcile(ctx, tx, host, "agent-revoked", now); err != nil {
				return err
			}
		}
		if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, Action: domain.AuditAgentRevoked,
			TargetType: domain.AuditTargetAgent, TargetID: id}); err != nil {
			return err
		}
		return nil
	})
}

// consumeEnrollment checks the registration's enrolment and, for a per-host
// token, marks it used. It returns audit details naming how the agent
// enrolled. The UPDATE re-checks used_at, so two registrations racing for one
// token cannot both succeed.
// consumedEnrollment is what a registration's enrolment allows.
type consumedEnrollment struct {
	details map[string]string
	tokenID string
	hostID  string // bind the agent to this managed host ("" for none)
	// workspaceID is the host's.
	workspaceID domain.WorkspaceID
}

func (s *Store) consumeEnrollment(ctx context.Context, tx *sql.Tx, enrollment resource.Enrollment, requestID, agentID string, now time.Time) (consumedEnrollment, error) {
	if enrollment.Shared {
		return consumedEnrollment{details: map[string]string{"enrollment": "shared_token"}}, nil
	}
	if enrollment.TokenHash == "" {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	token, err := scanToken(tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+enrollmentColumns+` FROM agent_enrollment_tokens
		WHERE token_hash = ? AND workspace_id = ?`), enrollment.TokenHash, domain.DefaultWorkspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("read enrollment token: %w", err)
	}
	if !token.Usable(now) || !token.Matches(enrollment.Hostname) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected
	}
	result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_enrollment_tokens SET used_at = ?, used_request_id = ?, used_by_agent = ?
		WHERE id = ? AND used_at IS NULL AND revoked_at IS NULL`), sqldialect.Time(now), requestID, agentID, token.ID)
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("consume enrollment token: %w", err)
	}
	if err := sqldialect.RowsAffected(result, resource.ErrEnrollmentRejected); err != nil {
		return consumedEnrollment{}, err
	}
	details := map[string]string{"enrollment": "token", "token_id": token.ID}
	if token.HostID != "" {
		details["host_id"] = token.HostID
	}
	consumed := consumedEnrollment{details: details, tokenID: token.ID, hostID: token.HostID}
	if consumed.hostID == "" {
		return consumed, nil
	}
	// The Host is kept before the agent and its binding are written: a deletion
	// holds the Host and then takes its binding.
	query := `SELECT workspace_id FROM managed_hosts WHERE id = ?`
	if s.dialect == sqldialect.PostgreSQL {
		query += ` FOR KEY SHARE`
	}
	err = tx.QueryRowContext(ctx, s.dialect.Bind(query), consumed.hostID).Scan(&consumed.workspaceID)
	if errors.Is(err, sql.ErrNoRows) {
		return consumedEnrollment{}, resource.ErrEnrollmentRejected // the host was deleted after the token was issued
	}
	if err != nil {
		return consumedEnrollment{}, fmt.Errorf("read host to bind: %w", err)
	}
	return consumed, nil
}

// bindHost binds the agent to the managed host its token names, replacing
// any earlier binding of that host or that agent (a replaced machine).
func (s *Store) bindHost(ctx context.Context, tx *sql.Tx, consumed consumedEnrollment, agentID string, now time.Time) error {
	if consumed.hostID == "" {
		return nil
	}
	ended, err := hosts.EndAgentIdentities(ctx, tx, s.dialect, consumed.hostID, agentID, now)
	if err != nil {
		return err
	}
	for _, id := range ended {
		if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: consumed.workspaceID, Action: domain.AuditAgentRevoked,
			TargetType: domain.AuditTargetAgent, TargetID: id, Details: map[string]string{"host_id": consumed.hostID, "reason": "replaced"}}); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, s.dialect.Bind(`DELETE FROM agent_host_bindings WHERE host_id = ? OR agent_id = ?`), consumed.hostID, agentID); err != nil {
		return fmt.Errorf("replace host binding: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO agent_host_bindings (host_id, workspace_id, agent_id, token_id, bound_at_ns)
		VALUES (?, ?, ?, ?, ?)`), consumed.hostID, consumed.workspaceID, agentID, consumed.tokenID, now.UnixNano()); err != nil {
		return fmt.Errorf("bind host: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO config_host_events (host_id, workspace_id, occurred_at) VALUES (?, ?, ?)
		ON CONFLICT (host_id) DO UPDATE SET occurred_at = excluded.occurred_at`), consumed.hostID, consumed.workspaceID, sqldialect.Time(now)); err != nil {
		return fmt.Errorf("record agent enrolment: %w", err)
	}
	if err := s.queueHostReconcile(ctx, tx, consumed.hostID, "agent-bound", now); err != nil {
		return err
	}
	return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: consumed.workspaceID, Action: domain.AuditAgentHostBound,
		TargetType: domain.AuditTargetAgent, TargetID: agentID,
		Details: map[string]string{"host_id": consumed.hostID, "token_id": consumed.tokenID}})
}

// HostAgent implements resource.AgentStore.
func (s *Store) HostAgent(ctx context.Context, workspaceID domain.WorkspaceID, hostID string) (*resource.Agent, error) {
	var epoch int64
	row := s.db.QueryRowContext(ctx, s.dialect.Bind(`SELECT `+prefixedAgentColumns+`, b.bound_at_ns FROM agent_host_bindings b
		JOIN agents a ON a.id = b.agent_id WHERE b.workspace_id = ? AND b.host_id = ? AND a.revoked_at IS NULL`), workspaceID, hostID)
	agent, err := scanAgent(scanFunc(func(dest ...any) error { return row.Scan(append(dest, &epoch)...) }))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrHostNotBound
	}
	if err != nil {
		return nil, fmt.Errorf("read host binding: %w", err)
	}
	agent.BindingEpoch = epoch
	return agent, nil
}

// scanFunc adapts a function to the row scanners.
type scanFunc func(...any) error

func (f scanFunc) Scan(dest ...any) error { return f(dest...) }

var prefixedAgentColumns = func() string {
	fields := strings.Split(agentColumns, ",")
	for i, field := range fields {
		fields[i] = "a." + strings.TrimSpace(field)
	}
	return strings.Join(fields, ", ")
}()

func mergeDetails(base, extra map[string]string) map[string]string {
	for key, value := range extra {
		base[key] = value
	}
	return base
}

const enrollmentColumns = `id, hostname, host_id, created_by, created_at, expires_at, used_at, used_by_agent, revoked_at`

func scanToken(row interface{ Scan(...any) error }) (*resource.EnrollmentToken, error) {
	var token resource.EnrollmentToken
	var hostname, usedAt, usedBy, revokedAt sql.NullString
	var created, expires string
	if err := row.Scan(&token.ID, &hostname, &token.HostID, &token.CreatedBy, &created, &expires, &usedAt, &usedBy, &revokedAt); err != nil {
		return nil, err
	}
	token.Hostname, token.UsedByAgent = hostname.String, usedBy.String
	var err error
	if token.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	if token.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if token.UsedAt, err = sqldialect.ParseNullTime(usedAt); err != nil {
		return nil, err
	}
	if token.RevokedAt, err = sqldialect.ParseNullTime(revokedAt); err != nil {
		return nil, err
	}
	return &token, nil
}

var (
	_ resource.EnrollmentTokenStore  = (*Store)(nil)
	_ resource.EnrollmentTokenPruner = (*Store)(nil)
)

// CreateEnrollmentToken stores a new token (its hash only) and audits it.
func (s *Store) CreateEnrollmentToken(ctx context.Context, token resource.EnrollmentToken) error {
	if token.ID == "" || len(token.Hash) != 64 || token.CreatedBy <= 0 {
		return fmt.Errorf("%w: incomplete enrollment token", domain.ErrInvalidInput)
	}
	return s.inTx(ctx, "enrollment token", func(ctx context.Context, tx *sql.Tx) error {
		var hostname any
		if token.Hostname != "" {
			hostname = token.Hostname
		}
		if token.HostID != "" {
			var exists int
			err := tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT 1 FROM managed_hosts WHERE id = ? AND workspace_id = ?`), token.HostID, domain.DefaultWorkspaceID).Scan(&exists)
			if errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("%w: no managed host %s", domain.ErrInvalidInput, token.HostID)
			}
			if err != nil {
				return fmt.Errorf("read host for enrollment token: %w", err)
			}
		}
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO agent_enrollment_tokens (id, workspace_id, token_hash, hostname, host_id,
		created_by, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`), token.ID, domain.DefaultWorkspaceID, token.Hash, hostname,
			token.HostID, token.CreatedBy, sqldialect.Time(token.CreatedAt), sqldialect.Time(token.ExpiresAt)); err != nil {
			return fmt.Errorf("insert enrollment token: %w", err)
		}
		details := map[string]string{"expires_at": sqldialect.Time(token.ExpiresAt)}
		if token.HostID != "" {
			details["host_id"] = token.HostID
		}
		if token.Hostname != "" {
			details["hostname"] = token.Hostname
		}
		if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: token.CreatedBy,
			Action: domain.AuditAgentEnrollmentTokenIssued, TargetType: domain.AuditTargetEnrollment, TargetID: token.ID,
			Details: details}); err != nil {
			return err
		}
		return nil
	})
}

// ListEnrollmentTokens implements resource.EnrollmentTokenStore.
func (s *Store) ListEnrollmentTokens(ctx context.Context, cursor string, limit int) ([]resource.EnrollmentToken, string, error) {
	limit = resource.PageLimit(limit)
	where, args := `workspace_id = ?`, []any{domain.DefaultWorkspaceID}
	if cursor != "" {
		at, id, err := resource.ParseTimeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		where, args = where+` AND (created_at < ? OR (created_at = ? AND id > ?))`, append(args, at, at, string(id))
	}
	// #nosec G202 -- enrollmentColumns and where are constants; values are bound.
	rows, err := s.db.QueryContext(ctx, s.dialect.Bind(`SELECT `+enrollmentColumns+` FROM agent_enrollment_tokens
		WHERE `+where+` ORDER BY created_at DESC, id LIMIT ?`), append(args, limit+1)...)
	if err != nil {
		return nil, "", fmt.Errorf("list enrollment tokens: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list enrollment tokens") }()
	tokens, err := collect(rows, scanToken)
	tokens, next := cutPage(tokens, limit, func(t resource.EnrollmentToken) string {
		return resource.OperationCursor(sqldialect.Time(t.CreatedAt), resource.ID(t.ID))
	})
	return tokens, next, err
}

// PruneEnrollmentTokens implements resource.EnrollmentTokenPruner: one bounded
// delete. A token lives a day at most, so its expiry also bounds when it was
// used or revoked, and one that can still enrol an agent never matches.
func (s *Store) PruneEnrollmentTokens(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	if limit <= 0 || cutoff.IsZero() || cutoff.After(time.Now()) {
		return 0, fmt.Errorf("%w: a past cutoff and a positive limit are required", domain.ErrInvalidInput)
	}
	n, err := txn.Delete(ctx, s.db, s.dialect, s.logger, "prune enrollment tokens", `DELETE FROM agent_enrollment_tokens WHERE id IN (
		SELECT id FROM agent_enrollment_tokens WHERE expires_at < ? LIMIT ?)`, sqldialect.Time(cutoff), limit)
	return int(n), err
}

// RevokeEnrollmentToken revokes an unused, unrevoked token.
func (s *Store) RevokeEnrollmentToken(ctx context.Context, id string, actorID int, now time.Time) error {
	return s.inTx(ctx, "enrollment token revocation", func(ctx context.Context, tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE agent_enrollment_tokens SET revoked_at = ?
		WHERE id = ? AND workspace_id = ? AND used_at IS NULL AND revoked_at IS NULL`), sqldialect.Time(now), id, domain.DefaultWorkspaceID)
		if err != nil {
			return fmt.Errorf("revoke enrollment token: %w", err)
		}
		if err := sqldialect.RowsAffected(result, resource.ErrEnrollmentTokenNotFound); err != nil {
			return err
		}
		if err := s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: domain.DefaultWorkspaceID, ActorUserID: actorID,
			Action: domain.AuditAgentEnrollmentTokenRevoked, TargetType: domain.AuditTargetEnrollment, TargetID: id}); err != nil {
			return err
		}
		return nil
	})
}

// queueHostReconcile asks the Control Manager to reconcile a host whose agent
// binding changed, so its Ready condition follows at once rather than at the
// next periodic resync (AUDIT F17-04).
func (s *Store) queueHostReconcile(ctx context.Context, tx *sql.Tx, hostID, change string, now time.Time) error {
	var workspaceID domain.WorkspaceID
	var generation, revision uint64
	err := tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT workspace_id, generation, revision FROM managed_hosts WHERE id = ?`), hostID).
		Scan(&workspaceID, &generation, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return nil // the host is gone; nothing to reconcile
	}
	if err != nil {
		return fmt.Errorf("read host to reconcile: %w", err)
	}
	event, err := eventing.NewHostEvent(eventing.HostSpecChanged, workspaceID, eventing.Subject{Kind: "host",
		ID: resource.ID(hostID), Generation: generation, Revision: revision}, change, now, "", "", nil)
	if err != nil {
		return fmt.Errorf("construct host reconcile event: %w", err)
	}
	return resources.InsertHostEvent(ctx, tx, s.dialect.Bind, event)
}
