// Package service holds the use cases behind the API: signing in, members and
// invitations, API tokens, the audit log, and managing Hosts, Operations,
// schedules, groups and Configurations. It checks permissions and rules, then
// reads or writes through the interfaces in domain. It knows nothing of HTTP.
package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const (
	apiTokenPrefix          = "mch_pat_"
	defaultAPITokenLifetime = 30 * 24 * time.Hour
	maxAPITokenLifetime     = 365 * 24 * time.Hour
	maxTokenEnvironments    = 50
)

type apiTokenService struct {
	store domain.AccessStore
	now   func() time.Time
}

var _ domain.APITokenService = (*apiTokenService)(nil)

// NewAPITokenService creates a new instance of the API token service with the provided store.
func NewAPITokenService(store domain.AccessStore) (domain.APITokenService, error) {
	if store == nil {
		return nil, errors.New("API token store is required")
	}
	return &apiTokenService{store: store, now: time.Now}, nil
}

func (s *apiTokenService) Create(ctx context.Context, principal domain.Principal, request domain.NewAPIToken) (*domain.IssuedAPIToken, error) {
	if ctx == nil {
		return nil, errors.New("API token context is required")
	}
	if !principal.Role.Allows(domain.PermissionTokenManage) || principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return nil, domain.ErrPermissionDenied
	}
	name, role, expiresInHours, environments := strings.TrimSpace(request.Name), request.Role, request.ExpiresInHours, request.Environments
	if name == "" || len(name) > 100 {
		return nil, fmt.Errorf("%w: token name must contain 1 to 100 characters", domain.ErrInvalidInput)
	}
	// API tokens are deliberately unable to mint owner-equivalent credentials.
	if role != domain.RoleOperator && role != domain.RoleReader {
		return nil, fmt.Errorf("%w: API token role must be operator or reader", domain.ErrInvalidInput)
	}
	if request.Only != "" && request.Only != domain.TokenOnlyImport {
		return nil, fmt.Errorf("%w: a token can only be limited to \"import\"", domain.ErrInvalidInput)
	}
	if request.Only == domain.TokenOnlyImport && role != domain.RoleOperator {
		return nil, fmt.Errorf("%w: a token that can only import needs the role operator", domain.ErrInvalidInput)
	}
	if expiresInHours < 0 || expiresInHours > int(maxAPITokenLifetime/time.Hour) {
		return nil, fmt.Errorf("%w: token lifetime must be 0 (default) or between 1 hour and 365 days", domain.ErrInvalidInput)
	}
	if len(environments) > maxTokenEnvironments {
		return nil, fmt.Errorf("%w: a token can list at most %d environments", domain.ErrInvalidInput, maxTokenEnvironments)
	}
	scope := make([]domain.TokenEnvironment, len(environments))
	for i, item := range environments {
		item.Environment = strings.TrimSpace(item.Environment)
		item.EnvironmentID = 0 // names only: the store resolves them (stored by ID)
		if item.Environment == "" {
			return nil, fmt.Errorf("%w: an environment name is required", domain.ErrInvalidInput)
		}
		scope[i] = item
	}
	lifetime := defaultAPITokenLifetime
	if expiresInHours > 0 {
		lifetime = time.Duration(expiresInHours) * time.Hour
	}

	secretBytes := make([]byte, 32)
	if _, err := rand.Read(secretBytes); err != nil {
		return nil, fmt.Errorf("generate API token: %w", err)
	}
	secret := apiTokenPrefix + base64.RawURLEncoding.EncodeToString(secretBytes)
	hash := sha256.Sum256([]byte(secret))
	created := s.now().UTC()
	expires := created.Add(lifetime)
	token := &domain.APIToken{
		UserID:      principal.UserID,
		WorkspaceID: principal.WorkspaceID,
		Name:        name,
		Role:        role,
		TokenHash:   hex.EncodeToString(hash[:]),
		CreatedAt:   created,
		ExpiresAt:   &expires,
		// The store checks the names and roles and keeps them by ID.
		Environments: scope,
		Only:         request.Only,
	}
	if err := s.store.CreateAPIToken(ctx, token); err != nil {
		return nil, fmt.Errorf("create API token: %w", err)
	}
	return &domain.IssuedAPIToken{APIToken: *token, Token: secret}, nil
}

func (s *apiTokenService) List(ctx context.Context, principal domain.Principal, cursor string, limit int) ([]domain.APIToken, string, error) {
	if ctx == nil {
		return nil, "", errors.New("API token context is required")
	}
	if !principal.Role.Allows(domain.PermissionTokenManage) || principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return nil, "", domain.ErrPermissionDenied
	}
	return s.store.ListAPITokens(ctx, principal.UserID, principal.WorkspaceID, cursor, limit)
}

func (s *apiTokenService) Revoke(ctx context.Context, principal domain.Principal, id int) error {
	if ctx == nil {
		return errors.New("API token context is required")
	}
	if !principal.Role.Allows(domain.PermissionTokenManage) || principal.UserID <= 0 || principal.WorkspaceID <= 0 {
		return domain.ErrPermissionDenied
	}
	if id <= 0 {
		return fmt.Errorf("%w: token ID must be positive", domain.ErrInvalidInput)
	}
	return s.store.RevokeAPIToken(ctx, id, principal.UserID, principal.WorkspaceID)
}

// HashAPIToken computes the SHA-256 hash of the given API token string and returns it as a hexadecimal string.
func HashAPIToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
