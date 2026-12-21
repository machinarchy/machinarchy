package accounts

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store/sqldialect"
)

// The environment allow-list of an API token (ADR-111 §5).

// tokenScope returns a scoped token's role in each listed environment: never
// nil, and empty when every listed environment is gone. Each role is capped by the token's own
// effective role and by what its creator holds in that environment now, so a
// downgrade of the creator lowers the token (ADR-111 §5).
func (s *Store) tokenScope(ctx context.Context, tokenID int, workspaceID domain.WorkspaceID, userID int, memberRole, tokenRole domain.Role) (map[int]domain.Role, error) {
	grants, err := s.tokenEnvironments(ctx, tokenID)
	if err != nil {
		return nil, err
	}
	creatorRoles, err := s.MemberEnvironmentRoles(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	scope := make(map[int]domain.Role, len(grants)) // non-nil even when empty
	for _, grant := range grants {
		role := domain.EffectiveRole(grant.Role, domain.RoleInEnvironment(memberRole, creatorRoles, grant.EnvironmentID))
		scope[grant.EnvironmentID] = domain.EffectiveRole(role, tokenRole)
	}
	return scope, nil
}

// tokenEnvironments reads one token's allow-list.
func (s *Store) tokenEnvironments(ctx context.Context, tokenID int) ([]domain.TokenEnvironment, error) {
	byToken, err := s.tokenEnvironmentRows(ctx, `WHERE api_token_environments.token_id = ?`, tokenID)
	return byToken[tokenID], err
}

// tokenEnvironmentRows reads allow-lists, by token ID.
func (s *Store) tokenEnvironmentRows(ctx context.Context, where string, args ...any) (map[int][]domain.TokenEnvironment, error) {
	rows, err := s.db.QueryContext(ctx, s.bind(`SELECT api_token_environments.token_id, environments.id, environments.name, api_token_environments.role
		FROM api_token_environments JOIN environments ON environments.id = api_token_environments.environment_id `+where+`
		ORDER BY api_token_environments.token_id, environments.name`), args...)
	if err != nil {
		return nil, fmt.Errorf("list API token environments: %w", err)
	}
	defer func() { sqldialect.CloseRows(rows, s.logger, "list API token environments") }()
	byToken := make(map[int][]domain.TokenEnvironment)
	for rows.Next() {
		var tokenID int
		var item domain.TokenEnvironment
		var role string
		if err := rows.Scan(&tokenID, &item.EnvironmentID, &item.Environment, &role); err != nil {
			return nil, fmt.Errorf("scan API token environment: %w", err)
		}
		item.Role = domain.Role(role)
		byToken[tokenID] = append(byToken[tokenID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate API token environments: %w", err)
	}
	return byToken, nil
}

// resolveTokenScope turns the names in a new token's allow-list into the
// workspace's environments (ADR-111 §5: stored by ID). An unknown or repeated
// environment, or a role above the token's own, is refused.
func (s *Store) resolveTokenScope(ctx context.Context, tx *sql.Tx, token *domain.APIToken) ([]domain.TokenEnvironment, error) {
	scope := make([]domain.TokenEnvironment, 0, len(token.Environments))
	seen := make(map[int]bool, len(token.Environments))
	for _, requested := range token.Environments {
		role := requested.Role
		if role == "" {
			role = token.Role
		}
		if !domain.ValidEnvironmentRole(role) || domain.HigherRole(role, token.Role) != token.Role {
			return nil, fmt.Errorf("%w: an environment role must be operator or reader and not above the token's role", domain.ErrInvalidInput)
		}
		var grant domain.TokenEnvironment
		err := tx.QueryRowContext(ctx, s.bind(`SELECT id, name FROM environments WHERE workspace_id = ? AND LOWER(name) = LOWER(?)`),
			token.WorkspaceID, strings.TrimSpace(requested.Environment)).Scan(&grant.EnvironmentID, &grant.Environment)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("%w: %w: %s", domain.ErrInvalidInput, domain.ErrEnvironmentNotFound, strings.TrimSpace(requested.Environment))
		}
		if err != nil {
			return nil, fmt.Errorf("read environment: %w", err)
		}
		if seen[grant.EnvironmentID] {
			return nil, fmt.Errorf("%w: environment %s is listed twice", domain.ErrInvalidInput, grant.Environment)
		}
		seen[grant.EnvironmentID] = true
		grant.Role = role
		scope = append(scope, grant)
	}
	return scope, nil
}
