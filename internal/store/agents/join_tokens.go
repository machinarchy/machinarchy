package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

var _ resource.JoinTokenStore = (*Store)(nil)

var _ resource.JoinForgetStore = (*Store)(nil)

// #nosec G101 -- column names, not credentials
const joinTokenColumns = `id, workspace_id, name, environment_id, labels, access_profile_id, connector, max_hosts, created_by, protection_confirmed,
	created_at, expires_at, revoked_at, refused_count, last_refused_at, forget_after_seconds,
	(SELECT COUNT(*) FROM join_hosts h WHERE h.token_id = join_tokens.id)`

func scanJoinToken(row interface{ Scan(...any) error }) (*resource.JoinToken, error) {
	var token resource.JoinToken
	var labels, profile, created, expires string
	var revoked, refused sql.NullString
	var forgetAfter, confirmed int64
	if err := row.Scan(&token.ID, &token.WorkspaceID, &token.Name, &token.EnvironmentID, &labels, &profile, &token.Connector, &token.MaxHosts,
		&token.CreatedBy, &confirmed, &created, &expires, &revoked, &token.Refused, &refused, &forgetAfter, &token.Hosts); err != nil {
		return nil, err
	}
	token.AccessProfileID = resource.ID(profile)
	token.ProtectionConfirmed = confirmed == 1
	if err := json.Unmarshal([]byte(labels), &token.Labels); err != nil {
		return nil, fmt.Errorf("decode join token labels: %w", err)
	}
	var err error
	if token.CreatedAt, err = sqldialect.ParseTime(created); err != nil {
		return nil, err
	}
	if token.ExpiresAt, err = sqldialect.ParseTime(expires); err != nil {
		return nil, err
	}
	if token.RevokedAt, err = sqldialect.ParseNullTime(revoked); err != nil {
		return nil, err
	}
	if token.LastRefusedAt, err = sqldialect.ParseNullTime(refused); err != nil {
		return nil, err
	}
	token.Lifetime = token.ExpiresAt.Sub(token.CreatedAt)
	token.ForgetAfter = time.Duration(forgetAfter) * time.Second
	return &token, nil
}

// CreateJoinToken stores a new token (its hash only) and audits it. A token
// that has ended gives up its name.
func (s *Store) CreateJoinToken(ctx context.Context, token resource.JoinToken) error {
	if token.ID == "" || len(token.Hash) != 64 || token.CreatedBy <= 0 || token.EnvironmentID <= 0 || token.Connector == "" {
		return fmt.Errorf("%w: incomplete join token", domain.ErrInvalidInput)
	}
	labels, err := json.Marshal(token.Labels)
	if err != nil {
		return err
	}
	taken := fmt.Errorf("%w: a join token named %q is still usable; revoke it first", resource.ErrAlreadyExists, token.Name)
	confirmed := 0
	if token.ProtectionConfirmed {
		confirmed = 1
	}
	return s.inTx(ctx, "join token", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_tokens SET holds_name = 0
			WHERE workspace_id = ? AND name = ? AND holds_name = 1 AND expires_at <= ?`),
			token.WorkspaceID, token.Name, sqldialect.Time(token.CreatedAt)); err != nil {
			return fmt.Errorf("retire ended join token: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO join_tokens (id, workspace_id, name, token_hash,
			environment_id, labels, access_profile_id, connector, max_hosts, created_by, created_at, expires_at, forget_after_seconds,
			protection_confirmed) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), token.ID, token.WorkspaceID, token.Name, token.Hash, token.EnvironmentID,
			string(labels), string(token.AccessProfileID), string(token.Connector), token.MaxHosts, token.CreatedBy, sqldialect.Time(token.CreatedAt),
			sqldialect.Time(token.ExpiresAt), int64(token.ForgetAfter/time.Second), confirmed); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return taken
			}
			return fmt.Errorf("insert join token: %w", err)
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: token.WorkspaceID, ActorUserID: token.CreatedBy,
			Action: domain.AuditJoinTokenCreated, TargetType: domain.AuditTargetJoinToken, TargetID: token.ID,
			Details: map[string]string{"name": token.Name, "environment_id": strconv.Itoa(token.EnvironmentID),
				"labels": string(labels), "access_profile_id": string(token.AccessProfileID),
				"max_hosts": strconv.Itoa(token.MaxHosts), "expires_at": sqldialect.Time(token.ExpiresAt),
				"forget_after": token.ForgetAfter.String()}})
	})
}

func (s *Store) readJoinToken(ctx context.Context, where string, value string) (*resource.JoinToken, error) {
	// #nosec G202 -- joinTokenColumns and where are constants; the value is bound.
	token, err := scanJoinToken(txn.Reader(ctx, s.db).QueryRowContext(ctx, s.dialect.Bind(`SELECT `+joinTokenColumns+
		` FROM join_tokens WHERE `+where+` AND workspace_id = ?`), value, domain.DefaultWorkspaceID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, resource.ErrJoinTokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read join token: %w", err)
	}
	return token, nil
}

// FindJoinToken implements resource.JoinTokenStore.
func (s *Store) FindJoinToken(ctx context.Context, hash string) (*resource.JoinToken, error) {
	return s.readJoinToken(ctx, `token_hash = ?`, hash)
}

// LockJoinToken implements resource.JoinTokenStore: the write locks the row.
func (s *Store) LockJoinToken(ctx context.Context, id string) (*resource.JoinToken, error) {
	var token *resource.JoinToken
	err := s.inTx(ctx, "join token lock", func(ctx context.Context, tx *sql.Tx) (err error) {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_tokens SET holds_name = holds_name WHERE id = ?`), id); err != nil {
			return fmt.Errorf("lock join token: %w", err)
		}
		token, err = s.readJoinToken(ctx, `id = ?`, id)
		return err
	})
	return token, err
}

// HostsAtAddress implements resource.JoinTokenStore. A host whose endpoint is
// a name is not resolved.
func (s *Store) HostsAtAddress(ctx context.Context, workspaceID domain.WorkspaceID, address netip.Addr) ([]resource.HostAtAddress, error) {
	rows, err := txn.Reader(ctx, s.db).QueryContext(ctx, s.dialect.Bind(`SELECT h.id, h.revision, h.access_target,
		COALESCE(j.token_id, ''), COALESCE(j.host_keys, '[]') FROM managed_hosts h
		LEFT JOIN join_hosts j ON j.host_id = h.id WHERE h.workspace_id = ?`), workspaceID)
	if err != nil {
		return nil, fmt.Errorf("read hosts at the address: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "hosts at an address") }()
	var found []resource.HostAtAddress
	for rows.Next() {
		var host resource.HostAtAddress
		var target, keys string
		if err := rows.Scan(&host.ID, &host.Revision, &target, &host.TokenID, &keys); err != nil {
			return nil, fmt.Errorf("read hosts at the address: %w", err)
		}
		var access resource.HostAccessTarget
		if err := json.Unmarshal([]byte(target), &access); err != nil {
			return nil, fmt.Errorf("decode access target of host %s: %w", host.ID, err)
		}
		name, _, err := net.SplitHostPort(access.Endpoint)
		if err != nil {
			name = strings.Trim(access.Endpoint, "[]")
		}
		if at, err := netip.ParseAddr(name); err != nil || at.Unmap() != address {
			continue
		}
		if err := json.Unmarshal([]byte(keys), &host.HostKeys); err != nil {
			return nil, fmt.Errorf("decode host keys of host %s: %w", host.ID, err)
		}
		found = append(found, host)
	}
	return found, rows.Err()
}

// HostHasRelationships implements resource.JoinTokenStore. The lock on the
// host row holds back the foreign key check of a new relationship.
func (s *Store) HostHasRelationships(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (bool, error) {
	var count int
	err := s.inTx(ctx, "host relationships of a join", func(ctx context.Context, tx *sql.Tx) error {
		if s.dialect == sqldialect.PostgreSQL {
			if _, err := tx.ExecContext(ctx, s.dialect.Bind(`SELECT id FROM managed_hosts WHERE workspace_id = ? AND id = ? FOR UPDATE`),
				workspaceID, string(hostID)); err != nil {
				return err
			}
		}
		return tx.QueryRowContext(ctx, s.dialect.Bind(`SELECT COUNT(*) FROM host_relationships
			WHERE workspace_id = ? AND (from_host_id = ? OR to_host_id = ?)`), workspaceID, string(hostID), string(hostID)).Scan(&count)
	})
	if err != nil {
		return false, fmt.Errorf("look up the relationships of a host: %w", err)
	}
	return count > 0, nil
}

// NoteJoinSilence implements resource.JoinTokenStore. One statement, so that
// joins at once, also of several replicas, agree on the start.
func (s *Store) NoteJoinSilence(ctx context.Context, hostID resource.ID, now time.Time, gap time.Duration) (time.Time, error) {
	var since string
	err := s.inTx(ctx, "join silence", func(ctx context.Context, tx *sql.Tx) error {
		return tx.QueryRowContext(ctx, s.dialect.Bind(`UPDATE join_hosts SET
			silent_since = CASE WHEN silent_seen_at IS NULL OR silent_seen_at < ? THEN ? ELSE silent_since END,
			silent_seen_at = ? WHERE host_id = ? RETURNING silent_since`),
			sqldialect.Time(now.Add(-gap)), sqldialect.Time(now), sqldialect.Time(now), string(hostID)).Scan(&since)
	})
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, resource.ErrHostNotFound
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("note the silence of a joined host: %w", err)
	}
	return sqldialect.ParseTime(since)
}

// ForgetJoinSilence implements resource.JoinTokenStore.
func (s *Store) ForgetJoinSilence(ctx context.Context, hostID resource.ID) error {
	return s.inTx(ctx, "join silence end", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_hosts SET silent_since = NULL, silent_seen_at = NULL
			WHERE host_id = ? AND silent_since IS NOT NULL`), string(hostID)); err != nil {
			return fmt.Errorf("forget the silence of a joined host: %w", err)
		}
		return nil
	})
}

// HostNameTaken implements resource.JoinTokenStore.
func (s *Store) HostNameTaken(ctx context.Context, workspaceID domain.WorkspaceID, name string) (bool, error) {
	var count int
	if err := txn.Reader(ctx, s.db).QueryRowContext(ctx, s.dialect.Bind(`SELECT COUNT(*) FROM managed_hosts
		WHERE workspace_id = ? AND name = ?`), workspaceID, name).Scan(&count); err != nil {
		return false, fmt.Errorf("look up host name: %w", err)
	}
	return count > 0, nil
}

// AddJoinHost implements resource.JoinTokenStore.
func (s *Store) AddJoinHost(ctx context.Context, token resource.JoinToken, host resource.Host, arrival resource.JoinArrival) error {
	keys, err := json.Marshal(append([]string{}, arrival.HostKeys...))
	if err != nil {
		return err
	}
	return s.inTx(ctx, "join", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO join_hosts (host_id, workspace_id, token_id, host_keys, joined_at)
			VALUES (?, ?, ?, ?, ?)`), string(host.Metadata.ID), token.WorkspaceID, token.ID, string(keys),
			sqldialect.Time(host.Metadata.CreatedAt)); err != nil {
			return fmt.Errorf("record joined host: %w", err)
		}
		details := map[string]string{"name": host.Metadata.Name, "token_id": token.ID, "token_name": token.Name,
			"address": arrival.Address}
		if arrival.AgentID != "" {
			details["agent_id"] = arrival.AgentID
		} else {
			details["host_keys"] = strings.Join(arrival.HostKeys, " ")
			details["trust"] = "host keys sent by the server with a join token"
		}
		if arrival.Replaced != "" {
			details["replaced_host_id"] = string(arrival.Replaced)
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: token.WorkspaceID, Action: domain.AuditResourceHostJoined,
			TargetType: domain.AuditTargetResourceHost, TargetID: string(host.Metadata.ID), Details: details})
	})
}

// TokenOfHost implements resource.JoinTokenStore.
func (s *Store) TokenOfHost(ctx context.Context, workspaceID domain.WorkspaceID, hostID resource.ID) (string, error) {
	var tokenID string
	err := txn.Reader(ctx, s.db).QueryRowContext(ctx, s.dialect.Bind(`SELECT token_id FROM join_hosts
		WHERE workspace_id = ? AND host_id = ?`), workspaceID, string(hostID)).Scan(&tokenID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("look up the join token of a host: %w", err)
	}
	return tokenID, nil
}

// RecordJoinRefusal implements resource.JoinTokenStore.
func (s *Store) RecordJoinRefusal(ctx context.Context, id string, now time.Time) error {
	return s.inTx(ctx, "join refusal", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_tokens SET refused_count = refused_count + 1, last_refused_at = ?
			WHERE id = ?`), sqldialect.Time(now), id); err != nil {
			return fmt.Errorf("count join refusal: %w", err)
		}
		return nil
	})
}

// ListJoinTokens implements resource.JoinTokenStore.
func (s *Store) ListJoinTokens(ctx context.Context, workspaceID domain.WorkspaceID, cursor string, limit int) ([]resource.JoinToken, string, error) {
	limit = resource.PageLimit(limit)
	where, args := `workspace_id = ?`, []any{workspaceID}
	if cursor != "" {
		at, id, err := resource.ParseTimeCursor(cursor)
		if err != nil {
			return nil, "", err
		}
		where, args = where+` AND (created_at < ? OR (created_at = ? AND id > ?))`, append(args, at, at, string(id))
	}
	// #nosec G202 -- joinTokenColumns and where are constants; values are bound.
	rows, err := s.db.QueryContext(ctx, s.dialect.Bind(`SELECT `+joinTokenColumns+` FROM join_tokens
		WHERE `+where+` ORDER BY created_at DESC, id LIMIT ?`), append(args, limit+1)...)
	if err != nil {
		return nil, "", fmt.Errorf("list join tokens: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list join tokens") }()
	tokens, err := collect(rows, scanJoinToken)
	tokens, next := cutPage(tokens, limit, func(t resource.JoinToken) string {
		return resource.OperationCursor(sqldialect.Time(t.CreatedAt), resource.ID(t.ID))
	})
	return tokens, next, err
}

// RevokeJoinToken revokes a token that is not revoked yet; its hosts stay.
func (s *Store) RevokeJoinToken(ctx context.Context, workspaceID domain.WorkspaceID, id string, actorID int, now time.Time) error {
	return s.inTx(ctx, "join token revocation", func(ctx context.Context, tx *sql.Tx) error {
		var name string
		err := tx.QueryRowContext(ctx, s.dialect.Bind(`UPDATE join_tokens SET revoked_at = ?, holds_name = 0
			WHERE id = ? AND workspace_id = ? AND revoked_at IS NULL RETURNING name`), sqldialect.Time(now), id, workspaceID).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return resource.ErrJoinTokenNotFound
		}
		if err != nil {
			return fmt.Errorf("revoke join token: %w", err)
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: workspaceID, ActorUserID: actorID,
			Action: domain.AuditJoinTokenRevoked, TargetType: domain.AuditTargetJoinToken, TargetID: id,
			Details: map[string]string{"name": name}})
	})
}

// ListForgettableHosts implements resource.JoinForgetStore. A revoked or ended
// token still forgets: its end only stops new servers.
func (s *Store) ListForgettableHosts(ctx context.Context, after resource.ID, limit int) (hosts []resource.JoinedHost, err error) {
	rows, err := txn.Reader(ctx, s.db).QueryContext(ctx, s.dialect.Bind(`SELECT h.workspace_id, h.host_id, t.id, t.name,
		t.forget_after_seconds, h.unanswered_seconds, h.checked_at, a.last_seen_at
		FROM join_hosts h JOIN join_tokens t ON t.id = h.token_id
		LEFT JOIN agent_host_bindings b ON b.host_id = h.host_id LEFT JOIN agents a ON a.id = b.agent_id
		WHERE t.forget_after_seconds > 0 AND h.host_id > ? ORDER BY h.host_id LIMIT ?`), string(after), limit)
	if err != nil {
		return nil, fmt.Errorf("list joined hosts: %w", err)
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var host resource.JoinedHost
		var id string
		var forgetAfter, unanswered int64
		var checked, seen sql.NullString
		if err := rows.Scan(&host.WorkspaceID, &id, &host.TokenID, &host.TokenName, &forgetAfter, &unanswered, &checked, &seen); err != nil {
			return nil, fmt.Errorf("read joined host: %w", err)
		}
		host.HostID = resource.ID(id)
		host.ForgetAfter, host.Unanswered = time.Duration(forgetAfter)*time.Second, time.Duration(unanswered)*time.Second
		if host.CheckedAt, err = sqldialect.ParseNullTime(checked); err != nil {
			return nil, err
		}
		if host.AgentSeenAt, err = sqldialect.ParseNullTime(seen); err != nil {
			return nil, err
		}
		hosts = append(hosts, host)
	}
	return hosts, rows.Err()
}

// AgentCameBack implements resource.JoinForgetStore.
func (s *Store) AgentCameBack(ctx context.Context, host resource.JoinedHost, now time.Time) (back bool, err error) {
	err = s.inTx(ctx, "look for a joined host's agent", func(ctx context.Context, tx *sql.Tx) error {
		query := `SELECT a.last_seen_at, a.lease_expires_at FROM agent_host_bindings b JOIN agents a ON a.id = b.agent_id WHERE b.host_id = ?`
		if s.dialect == sqldialect.PostgreSQL {
			// The host first, as its removal does, then the agent.
			if _, err := tx.ExecContext(ctx, s.dialect.Bind(`SELECT 1 FROM managed_hosts WHERE id = ? FOR UPDATE`), string(host.HostID)); err != nil {
				return fmt.Errorf("lock joined host: %w", err)
			}
			query += ` FOR UPDATE OF a`
		}
		var seenText, endsText string
		err := tx.QueryRowContext(ctx, s.dialect.Bind(query), string(host.HostID)).Scan(&seenText, &endsText)
		if errors.Is(err, sql.ErrNoRows) {
			back = false
			return nil
		}
		if err != nil {
			return fmt.Errorf("read joined host's agent: %w", err)
		}
		seen, err := sqldialect.ParseTime(seenText)
		if err != nil {
			return err
		}
		ends, err := sqldialect.ParseTime(endsText)
		if err != nil {
			return err
		}
		back = ends.After(now) || host.AgentSeenAt == nil || seen.After(*host.AgentSeenAt)
		return nil
	})
	return back, err
}

// RecordJoinHostCheck implements resource.JoinForgetStore.
func (s *Store) RecordJoinHostCheck(ctx context.Context, host resource.JoinedHost, unanswered time.Duration, now time.Time) error {
	previous := ""
	if host.CheckedAt != nil {
		previous = sqldialect.Time(*host.CheckedAt)
	}
	return s.inTx(ctx, "joined host check", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_hosts SET unanswered_seconds = ?, checked_at = ?
			WHERE host_id = ? AND COALESCE(checked_at, '') = ?`), int64(unanswered/time.Second), sqldialect.Time(now),
			string(host.HostID), previous); err != nil {
			return fmt.Errorf("record joined host check: %w", err)
		}
		return nil
	})
}

// RecordForgottenHost implements resource.JoinForgetStore.
func (s *Store) RecordForgottenHost(ctx context.Context, host resource.JoinedHost, name string) error {
	return s.inTx(ctx, "forget joined host", func(ctx context.Context, tx *sql.Tx) error {
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: host.WorkspaceID, Action: domain.AuditResourceHostForgotten,
			TargetType: domain.AuditTargetResourceHost, TargetID: string(host.HostID), Details: map[string]string{
				"name": name, "token_id": host.TokenID, "token_name": host.TokenName,
				"forget_after": host.ForgetAfter.String(), "unanswered": host.Unanswered.String()}})
	})
}
