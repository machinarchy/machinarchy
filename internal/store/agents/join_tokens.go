package agents

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/domain/resource"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

var _ resource.JoinTokenStore = (*Store)(nil)

// #nosec G101 -- column names, not credentials
const joinTokenColumns = `id, workspace_id, name, environment_id, labels, access_profile_id, max_hosts, created_by,
	created_at, expires_at, revoked_at, refused_count, last_refused_at,
	(SELECT COUNT(*) FROM join_hosts h WHERE h.token_id = join_tokens.id)`

func scanJoinToken(row interface{ Scan(...any) error }) (*resource.JoinToken, error) {
	var token resource.JoinToken
	var labels, profile, created, expires string
	var revoked, refused sql.NullString
	if err := row.Scan(&token.ID, &token.WorkspaceID, &token.Name, &token.EnvironmentID, &labels, &profile, &token.MaxHosts,
		&token.CreatedBy, &created, &expires, &revoked, &token.Refused, &refused, &token.Hosts); err != nil {
		return nil, err
	}
	token.AccessProfileID = resource.ID(profile)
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
	return &token, nil
}

// CreateJoinToken stores a new token (its hash only) and audits it. A token
// that has ended gives up its name.
func (s *Store) CreateJoinToken(ctx context.Context, token resource.JoinToken) error {
	if token.ID == "" || len(token.Hash) != 64 || token.CreatedBy <= 0 || token.EnvironmentID <= 0 {
		return fmt.Errorf("%w: incomplete join token", domain.ErrInvalidInput)
	}
	labels, err := json.Marshal(token.Labels)
	if err != nil {
		return err
	}
	taken := fmt.Errorf("%w: a join token named %q is still usable; revoke it first", resource.ErrAlreadyExists, token.Name)
	return s.inTx(ctx, "join token", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`UPDATE join_tokens SET holds_name = 0
			WHERE workspace_id = ? AND name = ? AND holds_name = 1 AND expires_at <= ?`),
			token.WorkspaceID, token.Name, sqldialect.Time(token.CreatedAt)); err != nil {
			return fmt.Errorf("retire ended join token: %w", err)
		}
		if _, err := tx.ExecContext(ctx, s.dialect.Bind(`INSERT INTO join_tokens (id, workspace_id, name, token_hash,
			environment_id, labels, access_profile_id, max_hosts, created_by, created_at, expires_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`), token.ID, token.WorkspaceID, token.Name, token.Hash, token.EnvironmentID,
			string(labels), string(token.AccessProfileID), token.MaxHosts, token.CreatedBy, sqldialect.Time(token.CreatedAt),
			sqldialect.Time(token.ExpiresAt)); err != nil {
			if sqldialect.IsUniqueViolation(err) {
				return taken
			}
			return fmt.Errorf("insert join token: %w", err)
		}
		return s.audit(ctx, tx, domain.AuditEvent{WorkspaceID: token.WorkspaceID, ActorUserID: token.CreatedBy,
			Action: domain.AuditJoinTokenCreated, TargetType: domain.AuditTargetJoinToken, TargetID: token.ID,
			Details: map[string]string{"name": token.Name, "environment_id": strconv.Itoa(token.EnvironmentID),
				"labels": string(labels), "access_profile_id": string(token.AccessProfileID),
				"max_hosts": strconv.Itoa(token.MaxHosts), "expires_at": sqldialect.Time(token.ExpiresAt)}})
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
