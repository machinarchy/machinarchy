package domain

import (
	"context"
	"errors"
	"time"
)

// Errors related to authorization and workspace membership.
var (
	ErrMembershipNotFound    = errors.New("workspace membership not found")
	ErrPermissionDenied      = errors.New("permission denied")
	ErrAPITokenNotFound      = errors.New("API token not found")
	ErrAPITokenAlreadyExists = errors.New("API token name already exists")
	ErrLastOwner             = errors.New("a workspace must keep at least one owner")
)

// Role represents a user's role within a workspace.
type Role string

// Valid roles are "owner", "operator", and "reader".
const (
	RoleOwner    Role = "owner"
	RoleOperator Role = "operator"
	RoleReader   Role = "reader"
)

// Permission represents a specific action that can be performed within the system.
type Permission string

// Valid permissions are defined for inventory, operations, tokens, members, audit, and runs.
const (
	PermissionInventoryRead  Permission = "inventory:read"
	PermissionInventoryWrite Permission = "inventory:write"
	PermissionOperationsRead Permission = "operations:read"
	PermissionTokenManage    Permission = "tokens:manage"
	PermissionMembersManage  Permission = "members:manage"
	PermissionAuditRead      Permission = "audit:read"
	PermissionRunsExecute    Permission = "runs:execute"
	// PermissionRunsRequest asks an owner to start a command that the person may
	// not start themselves (ADR-139). It starts nothing, and it counts only for
	// people and where the server allows it (RunApprovalPolicy.Requests).
	PermissionRunsRequest Permission = "runs:request"
	// PermissionRunsApprove decides runs that wait for approval (ADR-066). Owners only.
	PermissionRunsApprove Permission = "runs:approve"
	// The permissions below are held by owners only today. They name the
	// hard-coded owner checks so a later change can grant them per environment.

	// PermissionSecretsManage reads secret metadata and uses secret references.
	PermissionSecretsManage Permission = "secrets:manage"
	// PermissionConfigSecretsManage writes Configurations that reference secrets.
	PermissionConfigSecretsManage Permission = "config-secrets:manage" //nolint:gosec // a permission name, not a credential
	// PermissionConfigPoliciesManage writes Config Policies.
	PermissionConfigPoliciesManage Permission = "config-policies:manage"
	// PermissionRunsElevate starts runs that need elevated (root) privileges.
	PermissionRunsElevate Permission = "runs:elevate"
	// PermissionRuntimeManage changes runtime settings.
	PermissionRuntimeManage Permission = "runtime:manage"
	// PermissionEnvironmentsUnprotect removes protection from an environment.
	PermissionEnvironmentsUnprotect Permission = "environments:unprotect"
	// PermissionAccessProfilesManage writes access profiles and generates keys.
	PermissionAccessProfilesManage Permission = "access-profiles:manage"
)

// Principal is the authenticated identity attached to an API request. API
// tokens carry their own role but remain bound to the issuing user's workspace.
type Principal struct {
	UserID      int         `json:"-"`
	WorkspaceID WorkspaceID `json:"-"`
	Role        Role        `json:"-"`
	APITokenID  int         `json:"-"`
	Username    string      `json:"-"`
	// SessionID is set for a login session (not for API tokens).
	SessionID string `json:"-"`
	// EnvironmentRoles are a signed-in member's roles in single environments,
	// keyed by environment ID (ADR-111). Only the HTTP middleware fills it, and
	// only for login sessions of non-owners; API tokens carry none until they
	// have a scope of their own.
	EnvironmentRoles map[int]Role `json:"-"`
	// TokenEnvironments is the scope of an API token made with an environment
	// allow-list (ADR-111 §5): its role in each listed environment, already
	// capped by the creator's current role there, keyed by environment ID. Nil
	// means the token is not scoped. A scoped token has no role in an unlisted
	// environment, which it must not see.
	TokenEnvironments map[int]Role `json:"-"`
	// TokenOnly is what an API token is made for, such as TokenOnlyImport; ""
	// means everything that its role allows. The HTTP middleware refuses every
	// route that is not named for it, and all of them for a word it does not know.
	TokenOnly string `json:"-"`
}

// TokenOnlyImport is a token that can only bring files in (ADR-128 §7): it makes
// the list of an import, saves it and reads imports.
const TokenOnlyImport = "import"

// Scoped reports whether the principal is an API token limited to a list of
// environments (ADR-111 §5).
func (p Principal) Scoped() bool {
	return p.APITokenID != 0 && p.TokenEnvironments != nil
}

// SeesEnvironment reports whether an environment is visible to the principal.
// Everything is visible unless the principal is a scoped token, which sees only
// the environments in its allow-list (ADR-111 §5).
func (p Principal) SeesEnvironment(environmentID int) bool {
	if !p.Scoped() {
		return true
	}
	_, listed := p.TokenEnvironments[environmentID]
	return listed
}

// RoleIn is the principal's role in one environment: the higher of the
// workspace role and the environment role (ADR-111 §2). An API token's role is
// the same everywhere.
func (p Principal) RoleIn(environmentID int) Role {
	if p.Scoped() {
		return p.TokenEnvironments[environmentID] // "" when unlisted: no access
	}
	if p.APITokenID != 0 {
		return p.Role
	}
	return RoleInEnvironment(p.Role, p.EnvironmentRoles, environmentID)
}

// AllowsIn reports whether the principal holds permission in one environment.
// This is the one check every environment-scoped rule uses (ADR-111 §7).
func (p Principal) AllowsIn(permission Permission, environmentID int) bool {
	return p.RoleIn(environmentID).Allows(permission)
}

// AllowsSomewhere reports whether permission is held in at least one
// environment. It is the cheap first gate of a call whose environments are
// only known later; AllowsIn then decides for each of them.
func (p Principal) AllowsSomewhere(permission Permission) bool {
	if p.Scoped() {
		for _, role := range p.TokenEnvironments {
			if role.Allows(permission) {
				return true
			}
		}
		return false
	}
	if p.Role.Allows(permission) {
		return true
	}
	if p.APITokenID != 0 {
		return false
	}
	for _, role := range p.EnvironmentRoles {
		if role.Allows(permission) {
			return true
		}
	}
	return false
}

// Allows checks if the principal has the specified permission.
func (r Role) Allows(permission Permission) bool {
	switch r {
	case RoleOwner:
		return true
	case RoleOperator:
		return permission == PermissionInventoryRead ||
			permission == PermissionInventoryWrite ||
			permission == PermissionOperationsRead ||
			permission == PermissionRunsExecute ||
			permission == PermissionRunsRequest
	case RoleReader:
		return permission == PermissionInventoryRead || permission == PermissionOperationsRead ||
			permission == PermissionRunsRequest
	default:
		return false
	}
}

// ValidRole checks if the provided role is one of the defined valid roles.
func ValidRole(role Role) bool {
	return role == RoleOwner || role == RoleOperator || role == RoleReader
}

// RoleRaised reports whether a change from one workspace role to another gives
// more rights: reader, then operator, then owner.
func RoleRaised(from, to Role) bool {
	rank := map[Role]int{RoleReader: 1, RoleOperator: 2, RoleOwner: 3}
	return rank[to] > rank[from]
}

// EffectiveRole returns the less privileged of a credential role and current
// membership role so a token cannot outlive a membership downgrade.
func EffectiveRole(credential, membership Role) Role {
	if !ValidRole(credential) || !ValidRole(membership) {
		return ""
	}
	if credential == RoleReader || membership == RoleReader {
		return RoleReader
	}
	if credential == RoleOperator || membership == RoleOperator {
		return RoleOperator
	}
	return RoleOwner
}

// TokenScope is the role of a token with an environment allow-list in each
// listed environment, by environment ID: the listed one, but never above
// tokenRole, the token's effective role, nor above what its creator holds there
// now (ADR-111 §5). It is never nil: without grants the token reaches nothing.
func TokenScope(grants []TokenEnvironment, tokenRole, creatorRole Role, creatorRoles map[int]Role) map[int]Role {
	scope := make(map[int]Role, len(grants))
	for _, grant := range grants {
		role := EffectiveRole(grant.Role, RoleInEnvironment(creatorRole, creatorRoles, grant.EnvironmentID))
		scope[grant.EnvironmentID] = EffectiveRole(role, tokenRole)
	}
	return scope
}

// AccessStore defines the interface for managing workspace memberships and API tokens.
type AccessStore interface {
	GetWorkspaceRole(ctx context.Context, userID int, workspaceID WorkspaceID) (Role, error)
	ResolveAPIToken(ctx context.Context, tokenHash string) (*Principal, error)
	// ListAPITokens returns one page of a user's tokens, newest first, and the
	// cursor of the next one, "" on the last. A limit of 0 is the default.
	ListAPITokens(ctx context.Context, userID int, workspaceID WorkspaceID, cursor string, limit int) ([]APIToken, string, error)
	// GetAPIToken returns one token of a user, also an ended one;
	// ErrAPITokenNotFound when it was deleted or is somebody else's.
	GetAPIToken(ctx context.Context, id, userID int, workspaceID WorkspaceID) (*APIToken, error)
	CreateAPIToken(ctx context.Context, token *APIToken) error
	RevokeAPIToken(ctx context.Context, id, userID int, workspaceID WorkspaceID) error
}

// TokenHistory is how long ended API and enrolment tokens are kept before they
// are deleted. Until then the audit trail names whose token it was when an
// expired or revoked one is still used; what was issued and revoked stays there.
const TokenHistory = 90 * 24 * time.Hour

// APITokenPruner removes API tokens that ended long ago, for every user.
type APITokenPruner interface {
	// PruneAPITokens deletes up to limit tokens that expired, or were revoked,
	// before cutoff, and returns how many it deleted.
	PruneAPITokens(ctx context.Context, cutoff time.Time, limit int) (int, error)
}

// Bounds of a page of API tokens.
const (
	DefaultTokenPage = 100
	MaxTokenPage     = 500
)

// APIToken represents an API token associated with a user and workspace.
type APIToken struct {
	ID          int         `json:"id"`
	UserID      int         `json:"-"`
	WorkspaceID WorkspaceID `json:"-"`
	Name        string      `json:"name"`
	Role        Role        `json:"role"`
	TokenHash   string      `json:"-"`
	CreatedAt   time.Time   `json:"createdAt"`
	ExpiresAt   *time.Time  `json:"expiresAt,omitempty"`
	RevokedAt   *time.Time  `json:"revokedAt,omitempty"`
	// LastUsedAt is when the token last authenticated a request, to the minute; nil if never.
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
	// Environments is the token's allow-list (ADR-111 §5). Empty means every
	// environment. On creation only Environment (the name) and Role are needed:
	// the store fills EnvironmentID, which is what is kept.
	Environments []TokenEnvironment `json:"environments,omitempty"`
	// EnvironmentScoped says that the token was made with an allow-list. It
	// stays true when every listed environment is gone: the token then reaches
	// none, although Environments is empty. The store fills it.
	EnvironmentScoped bool `json:"-"`
	// Only is what the token is made for; empty means everything that its role
	// allows. It cannot be changed later.
	Only string `json:"only,omitempty" enums:"import"`
}

// NewAPIToken is a request for an API token.
type NewAPIToken struct {
	Name string
	Role Role
	// ExpiresInHours 0 means the default lifetime.
	ExpiresInHours int
	// Environments, when there are any, limits the token to them (ADR-111 §5).
	Environments []TokenEnvironment
	// Only is TokenOnlyImport, or empty.
	Only string
}

// TokenEnvironment is one entry of an API token's environment allow-list.
type TokenEnvironment struct {
	EnvironmentID int    `json:"environmentId,omitempty"`
	Environment   string `json:"environment" example:"staging"`
	// Role is the token's role in this environment: operator or reader, never
	// above the token's own role.
	Role Role `json:"role" enums:"operator,reader"`
}

// IssuedAPIToken represents an API token that has been issued to a user, including the token string.
type IssuedAPIToken struct {
	APIToken
	Token string `json:"token"`
}

// APITokenService defines the interface for managing API tokens, including creation, listing, and revocation.
type APITokenService interface {
	// Create issues a token. What it is limited to cannot be changed afterwards.
	Create(ctx context.Context, principal Principal, request NewAPIToken) (*IssuedAPIToken, error)
	// List returns one page of the caller's tokens and the cursor of the next
	// one, "" on the last.
	List(ctx context.Context, principal Principal, cursor string, limit int) ([]APIToken, string, error)
	Revoke(ctx context.Context, principal Principal, id int) error
}

// WorkspaceMember is a user's membership in a workspace.
type WorkspaceMember struct {
	UserID    int       `json:"id"`
	Username  string    `json:"username"`
	Email     string    `json:"email,omitempty"`
	Role      Role      `json:"role" enums:"owner,operator,reader"`
	CreatedAt time.Time `json:"createdAt"`
	// Pending is true until the person has used the activation link and chosen a
	// password.
	Pending bool `json:"pending,omitempty"`
	// SecondFactor is true when the person has set up a second factor (ADR-123).
	SecondFactor bool `json:"secondFactor"`
	// EnvironmentRoles are the member's roles in single environments; the higher of
	// one and Role applies there (ADR-111). Owners have none.
	EnvironmentRoles []MemberEnvironmentRole `json:"environmentRoles"`
}

// MemberService lets workspace owners inspect and change member roles. Only
// human owner sessions may use it; API-token principals are always refused.
type MemberService interface {
	List(ctx context.Context, principal Principal) ([]WorkspaceMember, error)
	// SetRole changes a member's role. It returns ErrUserNotFound when the user is
	// not a member and ErrLastOwner when the change would leave no owner.
	SetRole(ctx context.Context, principal Principal, userID int, role Role) (*WorkspaceMember, error)
	// Remove deletes a member's workspace access and API tokens, not the account.
	// It returns ErrUserNotFound when the user is not a member and ErrLastOwner
	// when the member is the only owner. An owner may remove themselves while
	// another owner remains.
	Remove(ctx context.Context, principal Principal, userID int) error
	// SetEnvironmentRole gives a member operator or reader in one environment, on
	// top of the workspace role. It returns ErrUserNotFound, ErrEnvironmentNotFound
	// and ErrEnvironmentRoleInvalid (an invalid role, or the member is an owner).
	SetEnvironmentRole(ctx context.Context, principal Principal, userID, environmentID int, role Role) (*WorkspaceMember, error)
	// ClearEnvironmentRole removes a member's role in one environment.
	ClearEnvironmentRole(ctx context.Context, principal Principal, userID, environmentID int) (*WorkspaceMember, error)
}
