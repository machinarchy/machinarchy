package accounts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
	"github.com/machinarchy/machinarchy/internal/store/txn"
)

// ---- workspace roles and API tokens ----------------------------------------

// GetWorkspaceRole returns a member's role.
func (s *Store) GetWorkspaceRole(ctx context.Context, userID int, workspaceID domain.WorkspaceID) (domain.Role, error) {
	var role string
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT role FROM workspace_memberships WHERE user_id = ? AND workspace_id = ?`),
		userID, workspaceID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", domain.ErrMembershipNotFound
	}
	if err != nil {
		return "", fmt.Errorf("query workspace membership: %w", err)
	}
	if !domain.ValidRole(domain.Role(role)) {
		return "", fmt.Errorf("invalid role %q in workspace membership", role)
	}
	return domain.Role(role), nil
}

// ResolveAPIToken returns the principal of a live token. The effective role
// is the lesser of the token's role and the owner's current membership.
func (s *Store) ResolveAPIToken(ctx context.Context, tokenHash string) (*domain.Principal, error) {
	if len(tokenHash) != 64 {
		return nil, domain.ErrAPITokenNotFound
	}
	var principal domain.Principal
	var tokenRole, memberRole string
	var scoped, useDue bool
	now := time.Now()
	err := s.db.QueryRowContext(ctx, s.bind(`SELECT t.id, t.user_id, t.workspace_id, t.role, u.username, m.role, t.environment_scoped, t.only_for,
			(t.last_used_at IS NULL OR t.last_used_at < ?)
		FROM api_tokens AS t
		JOIN users AS u ON u.id = t.user_id
		JOIN workspace_memberships AS m ON m.user_id = t.user_id AND m.workspace_id = t.workspace_id
		WHERE t.token_hash = ? AND t.revoked_at IS NULL AND t.expires_at > ?`), sqldialect.Time(now.Add(-apiTokenTouchInterval)), tokenHash, sqldialect.Time(now)).
		Scan(&principal.APITokenID, &principal.UserID, &principal.WorkspaceID, &tokenRole, &principal.Username, &memberRole, &scoped, &principal.TokenOnly, &useDue)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrAPITokenNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("resolve API token: %w", err)
	}
	principal.Role = domain.EffectiveRole(domain.Role(tokenRole), domain.Role(memberRole))
	if !domain.ValidRole(principal.Role) {
		return nil, domain.ErrAPITokenNotFound
	}
	if scoped {
		scope, err := s.tokenScope(ctx, principal.APITokenID, principal.WorkspaceID, principal.UserID, domain.Role(memberRole), principal.Role)
		if err != nil {
			return nil, err
		}
		principal.TokenEnvironments = scope
	}
	if useDue {
		s.touchAPIToken(ctx, principal.APITokenID, now)
	}
	return &principal, nil
}

// #nosec G101 -- column names, no credential.
const apiTokenColumns = `id, user_id, workspace_id, name, role, created_at, expires_at, revoked_at, last_used_at, only_for, environment_scoped`

// ListAPITokens implements domain.AccessStore. The cursor is the ID of the last
// token of the page before; IDs are never used again.
func (s *Store) ListAPITokens(ctx context.Context, userID int, workspaceID domain.WorkspaceID, cursor string, limit int) ([]domain.APIToken, string, error) {
	if limit < 0 {
		return nil, "", fmt.Errorf("%w: limit must not be negative", domain.ErrInvalidInput)
	}
	if limit == 0 {
		limit = domain.DefaultTokenPage
	}
	limit = min(limit, domain.MaxTokenPage)
	where, args := `user_id = ? AND workspace_id = ?`, []any{userID, workspaceID}
	if cursor != "" {
		before, err := strconv.Atoi(cursor)
		if err != nil || before <= 0 {
			return nil, "", fmt.Errorf("%w: invalid cursor", domain.ErrInvalidInput)
		}
		where, args = where+` AND id < ?`, append(args, before)
	}
	tokens, err := s.queryAPITokens(ctx, userID, workspaceID, where+` ORDER BY id DESC LIMIT ?`, append(args, limit+1)...)
	if err != nil || len(tokens) <= limit {
		return tokens, "", err
	}
	return tokens[:limit], strconv.Itoa(tokens[limit-1].ID), nil
}

// GetAPIToken implements domain.AccessStore.
func (s *Store) GetAPIToken(ctx context.Context, id, userID int, workspaceID domain.WorkspaceID) (*domain.APIToken, error) {
	tokens, err := s.queryAPITokens(ctx, userID, workspaceID, `user_id = ? AND workspace_id = ? AND id = ?`, userID, workspaceID, id)
	if err != nil {
		return nil, err
	}
	if len(tokens) == 0 {
		return nil, domain.ErrAPITokenNotFound
	}
	return &tokens[0], nil
}

// PruneAPITokens implements domain.APITokenPruner: one bounded delete, which
// takes the tokens' environments with them.
func (s *Store) PruneAPITokens(ctx context.Context, cutoff time.Time, limit int) (int, error) {
	if limit <= 0 || cutoff.IsZero() || cutoff.After(time.Now()) {
		return 0, fmt.Errorf("%w: a past cutoff and a positive limit are required", domain.ErrInvalidInput)
	}
	at := sqldialect.Time(cutoff)
	n, err := txn.Delete(ctx, s.db, s.dialect, s.logger, "prune API tokens", `DELETE FROM api_tokens WHERE id IN (
		SELECT id FROM api_tokens WHERE expires_at < ? OR revoked_at < ? LIMIT ?)`, at, at, limit)
	return int(n), err
}

// queryAPITokens reads the tokens of one user that match where, which is a
// constant of the callers, with their environments.
func (s *Store) queryAPITokens(ctx context.Context, userID int, workspaceID domain.WorkspaceID, where string, args ...any) ([]domain.APIToken, error) {
	if userID <= 0 || workspaceID <= 0 {
		return nil, fmt.Errorf("%w: user and workspace IDs must be positive", domain.ErrInvalidInput)
	}
	// #nosec G202 -- apiTokenColumns and where are constants; values are bound.
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT `+apiTokenColumns+` FROM api_tokens WHERE `+where), args...)
	if err != nil {
		return nil, fmt.Errorf("list API tokens: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list API tokens") }()
	tokens := make([]domain.APIToken, 0)
	for rows.Next() {
		var token domain.APIToken
		var role, createdAt, expiresAt string
		var revokedAt, lastUsedAt sql.NullString
		if err := rows.Scan(&token.ID, &token.UserID, &token.WorkspaceID, &token.Name, &role, &createdAt, &expiresAt, &revokedAt, &lastUsedAt, &token.Only, &token.EnvironmentScoped); err != nil {
			return nil, fmt.Errorf("scan API token: %w", err)
		}
		token.Role = domain.Role(role)
		if token.CreatedAt, err = sqldialect.ParseTime(createdAt); err != nil {
			return nil, err
		}
		expiry, err := sqldialect.ParseTime(expiresAt)
		if err != nil {
			return nil, err
		}
		token.ExpiresAt = &expiry
		if token.RevokedAt, err = sqldialect.ParseNullTime(revokedAt); err != nil {
			return nil, err
		}
		if token.LastUsedAt, err = sqldialect.ParseNullTime(lastUsedAt); err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate API tokens: %w", err)
	}
	if len(tokens) == 0 {
		return tokens, nil
	}
	// The page is ordered by ID, newest first.
	scopes, err := s.tokenEnvironmentRows(ctx, `JOIN api_tokens ON api_tokens.id = api_token_environments.token_id
		WHERE api_tokens.user_id = ? AND api_tokens.workspace_id = ? AND api_tokens.id BETWEEN ? AND ?`,
		userID, workspaceID, tokens[len(tokens)-1].ID, tokens[0].ID)
	if err != nil {
		return nil, err
	}
	for i := range tokens {
		tokens[i].Environments = scopes[tokens[i].ID]
	}
	return tokens, nil
}

// CreateAPIToken stores a token hash. Only its name, role and expiry reach the
// audit trail; the secret and its hash never do.
func (s *Store) CreateAPIToken(ctx context.Context, token *domain.APIToken) error {
	if token == nil || token.UserID <= 0 || token.WorkspaceID <= 0 ||
		(token.Role != domain.RoleOperator && token.Role != domain.RoleReader) || len(token.TokenHash) != 64 {
		return fmt.Errorf("%w: invalid API token record", domain.ErrInvalidInput)
	}
	if token.CreatedAt.IsZero() || token.ExpiresAt == nil || token.ExpiresAt.IsZero() {
		return fmt.Errorf("%w: API token timestamps are required", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin create API token transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "create API token")
	scope, err := s.resolveTokenScope(ctx, tx, token)
	if err != nil {
		return err
	}
	id, err := insertID(ctx, tx, s.bind(`INSERT INTO api_tokens (user_id, workspace_id, name, role, token_hash, created_at, expires_at, environment_scoped, only_for)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`), token.UserID, token.WorkspaceID, token.Name, string(token.Role), token.TokenHash,
		sqldialect.Time(token.CreatedAt), sqldialect.Time(*token.ExpiresAt), len(scope) > 0, token.Only)
	if err != nil {
		if sqldialect.IsUniqueViolation(err) {
			return fmt.Errorf("%w: %w", domain.ErrAPITokenAlreadyExists, err)
		}
		return fmt.Errorf("insert API token: %w", err)
	}
	for _, grant := range scope {
		if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO api_token_environments (token_id, environment_id, role) VALUES (?, ?, ?)`),
			id, grant.EnvironmentID, string(grant.Role)); err != nil {
			return fmt.Errorf("insert API token environment: %w", err)
		}
	}
	details := map[string]string{"name": token.Name, "role": string(token.Role),
		"expires_at": token.ExpiresAt.UTC().Format(time.RFC3339)}
	if len(scope) > 0 {
		parts := make([]string, len(scope))
		for i, grant := range scope {
			parts[i] = grant.Environment + "=" + string(grant.Role)
		}
		details["environments"] = strings.Join(parts, ",")
	}
	if token.Only != "" {
		details["only"] = token.Only
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{
		WorkspaceID: token.WorkspaceID, Action: domain.AuditAPITokenCreated,
		TargetType: domain.AuditTargetAPIToken, TargetID: fmt.Sprint(id),
		Details: details,
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit create API token transaction: %w", err)
	}
	token.ID = id
	token.Environments, token.EnvironmentScoped = scope, len(scope) > 0
	return nil
}

// RevokeAPIToken revokes a live token owned by userID.
func (s *Store) RevokeAPIToken(ctx context.Context, id, userID int, workspaceID domain.WorkspaceID) error {
	if id <= 0 || userID <= 0 || workspaceID <= 0 {
		return fmt.Errorf("%w: token, user, and workspace IDs must be positive", domain.ErrInvalidInput)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin revoke API token transaction: %w", err)
	}
	defer sqldialect.Rollback(tx, s.logger, "revoke API token")
	var name string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT name FROM api_tokens
		WHERE id = ? AND user_id = ? AND workspace_id = ? AND revoked_at IS NULL`), id, userID, workspaceID).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ErrAPITokenNotFound
	}
	if err != nil {
		return fmt.Errorf("read API token before revoke: %w", err)
	}
	result, err := tx.ExecContext(ctx, s.bind(`UPDATE api_tokens SET revoked_at = ?
		WHERE id = ? AND user_id = ? AND workspace_id = ? AND revoked_at IS NULL`), sqldialect.Time(time.Now()), id, userID, workspaceID)
	if err != nil {
		return fmt.Errorf("revoke API token: %w", err)
	}
	if err := sqldialect.RowsAffected(result, domain.ErrAPITokenNotFound); err != nil {
		return err
	}
	if err := s.appendAudit(ctx, tx, domain.AuditEvent{
		WorkspaceID: workspaceID, Action: domain.AuditAPITokenRevoked,
		TargetType: domain.AuditTargetAPIToken, TargetID: fmt.Sprint(id),
		Details: map[string]string{"name": name},
	}); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit revoke API token transaction: %w", err)
	}
	return nil
}

// ---- audit trail -------------------------------------------------------------

// auditLockClass namespaces the PostgreSQL advisory lock that serialises
// appends per workspace ("AU").
const auditLockClass = 0x4155

// AppendAudit records event inside tx, so it commits or rolls back with the
// change it describes. The managed-resource store uses it too.
func (s *Store) AppendAudit(ctx context.Context, tx *sql.Tx, event domain.AuditEvent) error {
	return s.appendAudit(ctx, tx, event)
}

// appendAudit links event to the workspace's hash chain. The actor comes from
// ctx (domain.WithAuditActor); without one the event is the system's. Appends
// are serialised per workspace: by an advisory lock on PostgreSQL, and by the
// single connection on SQLite.
func (s *Store) appendAudit(ctx context.Context, tx *sql.Tx, event domain.AuditEvent) error {
	if event.WorkspaceID <= 0 || event.Action == "" || event.TargetType == "" {
		return fmt.Errorf("%w: audit events need a workspace, action, and target type", domain.ErrInvalidInput)
	}
	if actor, ok := domain.AuditActorFrom(ctx); ok {
		event.ActorUserID, event.ActorUsername, event.ActorTokenID = actor.UserID, actor.Username, actor.APITokenID
		event.RequestID, event.Source = actor.RequestID, actor.Source
	}
	if event.Outcome == "" {
		event.Outcome = domain.AuditOutcomeSuccess
	}
	details, err := domain.SanitizeAuditDetails(event.Details)
	if err != nil {
		return err
	}
	event.Details = details
	if s.dialect == sqldialect.PostgreSQL {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1, $2)`, auditLockClass, event.WorkspaceID); err != nil {
			return fmt.Errorf("lock audit chain: %w", err)
		}
	}
	var prev string
	err = tx.QueryRowContext(ctx, s.bind(`SELECT hash FROM audit_events WHERE workspace_id = ? ORDER BY id DESC LIMIT 1`),
		event.WorkspaceID).Scan(&prev)
	if errors.Is(err, sql.ErrNoRows) {
		// No retained events: the chain continues from the newest prune
		// checkpoint, or starts at genesis if nothing was ever pruned.
		checkpoint, cerr := s.latestAuditCheckpoint(ctx, tx, event.WorkspaceID)
		switch {
		case cerr != nil:
			return cerr
		case checkpoint != nil:
			prev = checkpoint.LastHash
		default:
			prev = domain.AuditGenesisHash
		}
	} else if err != nil {
		return fmt.Errorf("read audit chain head: %w", err)
	}
	occurredAt := sqldialect.Time(time.Now())
	hash := domain.ComputeAuditHash(prev, occurredAt, event)
	encoded, err := json.Marshal(event.Details)
	if err != nil {
		return fmt.Errorf("marshal audit details: %w", err)
	}
	if _, err := tx.ExecContext(ctx, s.bind(`INSERT INTO audit_events (workspace_id, occurred_at, actor_user_id,
		actor_username, actor_token_id, request_id, source, action, target_type, target_id, outcome,
		details, prev_hash, hash) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		event.WorkspaceID, occurredAt, event.ActorUserID, event.ActorUsername, event.ActorTokenID,
		event.RequestID, event.Source, event.Action, event.TargetType, event.TargetID, event.Outcome,
		string(encoded), prev, hash); err != nil {
		return fmt.Errorf("insert audit event: %w", err)
	}
	return nil
}

const auditColumns = `id, workspace_id, occurred_at, actor_user_id, actor_username, actor_token_id,
	request_id, source, action, target_type, target_id, outcome, details, prev_hash, hash`

func scanAuditEvent(row interface{ Scan(...any) error }) (domain.StoredAuditEvent, error) {
	var stored domain.StoredAuditEvent
	var details string
	if err := row.Scan(&stored.ID, &stored.WorkspaceID, &stored.OccurredAtText, &stored.ActorUserID,
		&stored.ActorUsername, &stored.ActorTokenID, &stored.RequestID, &stored.Source, &stored.Action,
		&stored.TargetType, &stored.TargetID, &stored.Outcome, &details, &stored.PrevHash, &stored.Hash); err != nil {
		return stored, err
	}
	stored.Details = map[string]string{}
	if err := json.Unmarshal([]byte(details), &stored.Details); err != nil {
		return stored, fmt.Errorf("decode audit details of event %d: %w", stored.ID, err)
	}
	if parsed, err := time.Parse(time.RFC3339Nano, stored.OccurredAtText); err == nil {
		stored.OccurredAt = parsed
	}
	return stored, nil
}

// auditPlanExpr is the plan an event's details name, or NULL, written exactly as
// in idx_audit_events_plan, so that a search reads the index and not the details.
var auditPlanExpr = map[sqldialect.Dialect]string{
	sqldialect.SQLite:     `json_extract(details, '$.plan_id')`,
	sqldialect.PostgreSQL: `substring(details from '"plan_id":"([^"]*)"')`,
}

// AuditListQuery is the query of ListAuditEvents for a normalized filter.
func AuditListQuery(dialect sqldialect.Dialect, workspaceID domain.WorkspaceID, filter domain.AuditFilter) (string, []any) {
	query := `SELECT ` + auditColumns + ` FROM audit_events WHERE workspace_id = ?`
	args := []any{workspaceID}
	if filter.Action != "" {
		query += ` AND action = ?`
		args = append(args, filter.Action)
	}
	if filter.TargetType != "" {
		query += ` AND target_type = ?`
		args = append(args, filter.TargetType)
	}
	if filter.TargetID != "" {
		query += ` AND target_id = ?`
		args = append(args, filter.TargetID)
	}
	if filter.PlanID != "" {
		query += ` AND ` + auditPlanExpr[dialect] + ` = ?`
		args = append(args, filter.PlanID)
	}
	if filter.BeforeID > 0 {
		query += ` AND id < ?`
		args = append(args, filter.BeforeID)
	}
	return query + ` ORDER BY id DESC LIMIT ?`, append(args, filter.Limit)
}

// ListAuditEvents lists a workspace's events newest first.
func (s *Store) ListAuditEvents(ctx context.Context, workspaceID domain.WorkspaceID, filter domain.AuditFilter) ([]domain.AuditEvent, error) {
	filter, err := domain.NormalizeAuditFilter(filter)
	if err != nil {
		return nil, err
	}
	query, args := AuditListQuery(s.dialect, workspaceID, filter)
	rows, err := s.db.QueryContext(ctx, s.bind(query), args...)
	if err != nil {
		return nil, fmt.Errorf("list audit events: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list audit events") }()
	events := make([]domain.AuditEvent, 0, filter.Limit)
	for rows.Next() {
		stored, err := scanAuditEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, stored.AuditEvent)
	}
	return events, rows.Err()
}

// VerifyAuditChain checks a workspace's whole chain in pages, without a lock.
func (s *Store) VerifyAuditChain(ctx context.Context, workspaceID domain.WorkspaceID) (*domain.AuditVerification, error) {
	walk, err := s.walkAudit(ctx, workspaceID, 0)
	if err != nil {
		return nil, err
	}
	walk.result.Checkpoint = walk.checkpoint
	return &walk.result, nil
}
