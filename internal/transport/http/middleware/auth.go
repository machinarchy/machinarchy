package middleware

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
)

// SessionCookieName is the name of the login-session cookie. A Secure cookie
// has the __Host- prefix: a browser accepts it only from this host over HTTPS
// with Path=/ and no Domain, so a sibling subdomain cannot plant one.
func SessionCookieName(secure bool) string {
	if secure {
		return "__Host-auth_token"
	}
	return "auth_token"
}

// JWTAuth authenticates a request with a login-session token (cookie or
// bearer) or an API token (bearer "mch_pat_…"). A session token must verify
// against the keyring (by kid) and name a session that is still active
// (AUDIT S-08): one query that also returns the user's current role.
// secureCookie selects the cookie's name; the other name is ignored.
// A refused credential is reported to rejections, which may be nil; the
// response never depends on it.
func JWTAuth(keys *sessionkey.Keyring, maxLifetime time.Duration, secureCookie bool, access domain.AccessStore, sessions domain.SessionStore, rejections *TokenAuditor) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			if keys == nil || access == nil || sessions == nil {
				return httperr.Status(c, http.StatusInternalServerError, "authentication is not configured")
			}
			tokenString, viaCookie := tokenFromRequest(c, SessionCookieName(secureCookie))
			if tokenString == "" {
				return unauthorized(c)
			}
			if strings.HasPrefix(tokenString, "mch_pat_") {
				if BearerToken(c) == "" {
					rejections.invalid(c, domain.TokenRejectedAPICookie)
					return unauthorized(c)
				}
				return authenticateAPIToken(c, next, access, rejections, tokenString)
			}

			now := time.Now()
			claims, err := keys.Parse(tokenString, maxLifetime, now)
			if err != nil {
				rejections.invalid(c, domain.TokenRejectedInvalid)
				return unauthorized(c)
			}
			resolve := func(ctx context.Context) (domain.Principal, error) {
				role, err := sessions.GetSessionRole(ctx, claims.SessionID, claims.UserID, claims.WorkspaceID, time.Now())
				return domain.Principal{
					UserID: claims.UserID, WorkspaceID: claims.WorkspaceID,
					Role: role, Username: claims.Username, SessionID: claims.SessionID,
				}, err
			}
			principal, err := resolve(c.Request().Context())
			if errors.Is(err, domain.ErrSessionNotFound) {
				rejections.sessionEnded(c, claims)
				return unauthorized(c)
			}
			if err != nil {
				return httperr.Unexpected(c, err, "unable to validate authorization")
			}

			c.Set(cookieAuthKey, viaCookie)
			SetPrincipal(c, principal)
			c.Set(principalNowKey, resolve)
			return next(c)
		}
	}
}

func authenticateAPIToken(c echo.Context, next echo.HandlerFunc, access domain.AccessStore, rejections *TokenAuditor, token string) error {
	hash := sha256.Sum256([]byte(token))
	resolve := func(ctx context.Context) (domain.Principal, error) {
		principal, err := access.ResolveAPIToken(ctx, hex.EncodeToString(hash[:]))
		if err == nil && (principal == nil || principal.UserID <= 0 || principal.WorkspaceID <= 0 || !domain.ValidRole(principal.Role)) {
			err = domain.ErrAPITokenNotFound
		}
		if err != nil {
			return domain.Principal{}, err
		}
		return *principal, nil
	}
	principal, err := resolve(c.Request().Context())
	if errors.Is(err, domain.ErrAPITokenNotFound) {
		rejections.apiToken(c, token)
		return unauthorized(c)
	}
	if err != nil {
		return httperr.Unexpected(c, err, "unable to validate authorization")
	}
	SetPrincipal(c, principal)
	c.Set(principalNowKey, resolve)
	return next(c)
}

const principalNowKey = "auth.principalNow"

type principalResolver = func(context.Context) (domain.Principal, error)

// PrincipalNow resolves the credential of a request again, for a request that
// stays open: what a session or token may do can change meanwhile, or it can
// end, which is an error. Without JWTAuth it is the principal of the request.
func PrincipalNow(c echo.Context) func(context.Context) (domain.Principal, error) {
	if resolve, ok := c.Get(principalNowKey).(principalResolver); ok {
		return resolve
	}
	return func(context.Context) (domain.Principal, error) {
		principal, ok := Principal(c)
		if !ok {
			return domain.Principal{}, domain.ErrPermissionDenied
		}
		return principal, nil
	}
}

// EnvironmentRoles adds a signed-in member's environment roles to the
// principal (ADR-111), so the services can ask what it may do in one
// environment. Owners hold every role everywhere and API tokens carry their
// own scope, so neither costs a query. Place it after JWTAuth.
func EnvironmentRoles(store domain.MemberEnvironmentRoleStore) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok || store == nil {
				return next(c)
			}
			addRoles := func(ctx context.Context, principal domain.Principal) (domain.Principal, error) {
				if principal.APITokenID != 0 || principal.Role == domain.RoleOwner {
					return principal, nil
				}
				roles, err := store.MemberEnvironmentRoles(ctx, principal.WorkspaceID, principal.UserID)
				principal.EnvironmentRoles = roles
				return principal, err
			}
			principal, err := addRoles(c.Request().Context(), principal)
			if err != nil {
				return httperr.Unexpected(c, err, "unable to validate authorization")
			}
			SetPrincipal(c, principal)
			if resolve, ok := c.Get(principalNowKey).(principalResolver); ok {
				c.Set(principalNowKey, func(ctx context.Context) (domain.Principal, error) {
					principal, err := resolve(ctx)
					if err != nil {
						return principal, err
					}
					return addRoles(ctx, principal)
				})
			}
			return next(c)
		}
	}
}

// ExplainRefusals makes a refused request of a signed-in member say what is
// missing and who can help (ADR-131 §3). Place it after EnvironmentRoles. The
// environments are read only when a request is refused.
func ExplainRefusals(environments domain.EnvironmentStore) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			httperr.SetRefusalExplainer(c, func(err error) string {
				principal, ok := Principal(c)
				if !ok {
					return ""
				}
				var roles []domain.MemberEnvironmentRole
				if len(principal.EnvironmentRoles) > 0 && environments != nil {
					all, listErr := environments.ListEnvironments(c.Request().Context(), principal.WorkspaceID)
					if listErr != nil {
						return ""
					}
					roles = domain.NamedEnvironmentRoles(principal.EnvironmentRoles, all)
				}
				return domain.Refusal(c.Request().Method, c.Path(), principal, roles, err)
			})
			return next(c)
		}
	}
}

// scopedTokenRoutes are the only routes a token limited to some environments
// may call (ADR-111 §5). Each one filters or checks by environment in its
// service. Every other route is refused, so a route that does not know about
// environments can never leak one: a new route stays closed to scoped tokens
// until it is added here with its filter and a test.
var scopedTokenRoutes = map[string]bool{
	"GET /me":                                            true,
	"GET /environments":                                  true, // the handler lists only the token's environments
	"GET /managed/hosts":                                 true, // the service leaves other environments out
	"GET /managed/hosts/:id":                             true, // another environment answers not found
	"POST /managed/operations":                           true, // needs runs:execute in every environment touched
	"POST /managed/operations/preview":                   true,
	"GET /managed/operations":                            true, // the service lists only runs whose Hosts are all in listed environments
	"GET /managed/operations/:id":                        true, // another environment answers not found
	"GET /managed/operations/:id/targets/:hostId/output": true, // as the run it belongs to
	"POST /managed/imports":                              true, // each line is checked in its environment; what has none is refused
	"GET /managed/imports":                               true, // the service lists only imports that hold nothing outside them
	"GET /managed/imports/:id":                           true, // any other answers not found
	"GET /managed/imports/:id/numbers":                   true,
	"GET /managed/imports/:id/numbers/:number":           true, // the file only when every line of it is in them
}

// limitedTokenRoutes are the only routes that a token made for one kind of work
// may call, by that kind (ADR-128 §7). A new route stays closed to it until it is
// added here. Going back to an earlier number and exporting are not among them.
var limitedTokenRoutes = map[string]map[string]bool{
	domain.TokenOnlyImport: {
		"POST /managed/imports":                    true,
		"GET /managed/imports":                     true,
		"GET /managed/imports/:id":                 true,
		"GET /managed/imports/:id/numbers":         true,
		"GET /managed/imports/:id/numbers/:number": true,
	},
}

// ScopedTokenRoutes refuses a token limited to some environments on every
// route not listed in scopedTokenRoutes, and a token made for one kind of work on
// every route not listed for it. A token that is both needs both. Place it after
// JWTAuth.
func ScopedTokenRoutes() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok {
				return next(c)
			}
			route := c.Path()
			if i := strings.Index(route, "/v1/"); i >= 0 {
				route = route[i+len("/v1"):]
			}
			route = c.Request().Method + " " + route
			if principal.TokenOnly != "" && !limitedTokenRoutes[principal.TokenOnly][route] {
				markDenied(c, DeniedLimitedToken)
				return httperr.Status(c, http.StatusForbidden, "this token can only "+principal.TokenOnly+" and cannot use this route")
			}
			if principal.Scoped() && !scopedTokenRoutes[route] {
				markDenied(c, DeniedScopedToken)
				return httperr.Status(c, http.StatusForbidden, "this token is limited to some environments and cannot use this route")
			}
			return next(c)
		}
	}
}

// RequirePermission returns middleware that enforces the specified permission
// for the authenticated principal.
// It rejects requests from principals that lack the required permission.
func RequirePermission(permission domain.Permission) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok {
				return httperr.Unauthorized(c)
			}
			if !principal.Role.Allows(permission) {
				markDenied(c, string(permission))
				return httperr.FromError(c, domain.ErrPermissionDenied)
			}
			return next(c)
		}
	}
}

// RequireHuman prevents machine credentials from creating or revoking other
// credentials. API-token principals must be managed through a user session.
func RequireHuman() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok {
				return httperr.Unauthorized(c)
			}
			if principal.APITokenID != 0 {
				markDenied(c, DeniedHumanSession)
				return httperr.Status(c, http.StatusForbidden, "a user session is required")
			}
			return next(c)
		}
	}
}

// RequireOwner restricts management endpoints to workspace owners. It is
// intentionally separate from authentication and requires a human session.
func RequireOwner() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			principal, ok := Principal(c)
			if !ok {
				return httperr.Unauthorized(c)
			}
			if principal.Role != domain.RoleOwner || principal.APITokenID != 0 {
				markDenied(c, DeniedOwnerOnly)
				return httperr.FromError(c, domain.ErrPermissionDenied)
			}
			return next(c)
		}
	}
}

// tokenFromRequest returns the bearer token, or else the session cookie's,
// and says which it was.
func tokenFromRequest(c echo.Context, cookieName string) (token string, viaCookie bool) {
	if token := BearerToken(c); token != "" {
		return token, false
	}
	if cookie, err := c.Cookie(cookieName); err == nil && cookie.Value != "" {
		return cookie.Value, true
	}
	return "", false
}

// BearerToken returns the token of an "Authorization: Bearer" header, the
// scheme in any case, or "".
func BearerToken(c echo.Context) string {
	const bearerPrefix = "Bearer "
	header := c.Request().Header.Get(echo.HeaderAuthorization)
	if len(header) < len(bearerPrefix) || !strings.EqualFold(header[:len(bearerPrefix)], bearerPrefix) {
		return ""
	}
	return strings.TrimSpace(header[len(bearerPrefix):])
}

func unauthorized(c echo.Context) error {
	return httperr.Status(c, http.StatusUnauthorized, "invalid or expired authorization token")
}

// principalKey is unexported so that SetPrincipal and Principal are the only
// way in and out of the Echo context.
const principalKey = "machinarchy.principal"

// SetPrincipal records who the request was authenticated as.
func SetPrincipal(c echo.Context, principal domain.Principal) {
	c.Set(principalKey, principal)
}

// Principal retrieves the authenticated principal from the Echo context.
// It returns the principal and true if one is available, or a zero-value
// principal and false otherwise.
func Principal(c echo.Context) (domain.Principal, bool) {
	principal, ok := c.Get(principalKey).(domain.Principal)
	return principal, ok && principal.UserID > 0 && principal.WorkspaceID > 0
}
