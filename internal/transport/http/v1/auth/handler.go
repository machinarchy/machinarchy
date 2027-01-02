// Package auth provides HTTP handlers and routes for authentication operations,
// including registration, login, and session management.
package auth

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/machinarchy/machinarchy/internal/transport/http/httperr"
	"github.com/machinarchy/machinarchy/internal/transport/http/jsonbody"
	"github.com/machinarchy/machinarchy/internal/transport/http/middleware"

	"github.com/labstack/echo/v4"
	"github.com/machinarchy/machinarchy/internal/domain"
)

// Handler handles HTTP requests for authentication operations.
type Handler struct {
	authService    domain.AuthService
	secureCookie   bool
	sessionTTL     time.Duration
	signupEnabled  atomic.Bool
	signupProvider func() bool
	tokens         TokenLookup
	ownerFactor    middleware.SecondFactorReader
	environments   domain.EnvironmentStore
	runApproval    domain.RunApprovalPolicy
}

// TokenLookup finds the API token a request was made with, for GET /me.
type TokenLookup interface {
	GetAPIToken(ctx context.Context, id, userID int, workspaceID domain.WorkspaceID) (*domain.APIToken, error)
}

// SetTokenLookup enables tokenName and expiresAt in GET /api/v1/me.
func (h *Handler) SetTokenLookup(tokens TokenLookup) { h.tokens = tokens }

// SetOwnerSecondFactor tells the handler that owners need a second factor; nil:
// they do not.
func (h *Handler) SetOwnerSecondFactor(factors middleware.SecondFactorReader) {
	h.ownerFactor = factors
}

// MeResponse is the caller's account plus how it signed in. role, authMethod
// and, for an API token, tokenId, tokenName and expiresAt are additive: an
// older server returns only the account. No secret is ever included.
type MeResponse struct {
	domain.UserResponse
	// Role is the caller's effective role in the workspace.
	Role domain.Role `json:"role,omitempty"`
	// EnvironmentRoles are a signed-in member's roles in single environments
	// (ADR-131 §3). They only add to Role.
	EnvironmentRoles []domain.MemberEnvironmentRole `json:"environmentRoles,omitempty"`
	// AuthMethod is "session" (a login session) or "api_token".
	AuthMethod string `json:"authMethod,omitempty"`
	TokenID    int    `json:"tokenId,omitempty"`
	TokenName  string `json:"tokenName,omitempty"`
	// ExpiresAt is when the API token stops working.
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// SecondFactorSetupRequired says that this session can only set up a second
	// factor: the server requires one of its owners.
	SecondFactorSetupRequired bool `json:"secondFactorSetupRequired,omitempty"`
	// RunRequests says that the caller can ask an owner for a command where they
	// may not run it themselves (askApproval, ADR-139). Never for an API token.
	RunRequests bool `json:"runRequests,omitempty"`
}

// NewHandler creates an authentication HTTP handler using the provided
// authentication service and cookie and signup settings. sessionTTL is the
// lifetime of a login session, and so of its cookie.
func NewHandler(as domain.AuthService, secureCookie, signupEnabled bool, sessionTTL time.Duration) *Handler {
	h := &Handler{authService: as, secureCookie: secureCookie, sessionTTL: sessionTTL}
	h.signupEnabled.Store(signupEnabled)
	return h
}

// SetEnvironments gives the handler the names of the environments that a
// member has a role in.
func (h *Handler) SetEnvironments(store domain.EnvironmentStore) { h.environments = store }

// SetRunApproval tells the handler who can ask an owner for a command.
func (h *Handler) SetRunApproval(policy domain.RunApprovalPolicy) { h.runApproval = policy }

func (h *Handler) SetSignupEnabledProvider(provider func() bool) { h.signupProvider = provider }

// SignUpRequest represents the payload required to register a new user.
type SignUpRequest struct {
	Username string `json:"username" binding:"required" example:"operator"`
	Email    string `json:"email" example:"operator@example.com"`
	Password string `json:"password" binding:"required" example:"use-a-secret-with-12+-bytes"`
}

// LoginRequest represents the credentials submitted during authentication.
type LoginRequest struct {
	Email    string `json:"email,omitempty" example:"operator@example.com"`
	Username string `json:"username,omitempty" example:"operator"`
	Password string `json:"password" binding:"required" example:"account-password"`
	// Code is a code of the authenticator app or a recovery code, for an owner
	// with a second factor.
	Code string `json:"code,omitempty" example:"123456"`
}

// ErrorResponse is the API error document (see package httperr).
type ErrorResponse = httperr.Body

// MessageResponse represents a simple API response containing a message.
type MessageResponse struct {
	Message string `json:"message"`
}

func setAuthCookie(c echo.Context, token string, secure bool, ttl time.Duration) {
	// #nosec G124 -- Secure is controlled by the application's HTTPS configuration.
	cookie := &http.Cookie{
		Name:     middleware.SessionCookieName(secure),
		Value:    token,
		Expires:  time.Now().Add(ttl),
		MaxAge:   int(ttl.Seconds()),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		Path:     "/",
	}

	c.SetCookie(cookie)
}

func clearAuthCookie(c echo.Context, secure bool) {
	// #nosec G124 -- Secure matches the application's HTTPS configuration.
	cookie := &http.Cookie{
		Name:     middleware.SessionCookieName(secure),
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		Expires:  time.Now().Add(-1 * time.Hour),
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}

	c.SetCookie(cookie)
}

// SignUp creates a user account and sets the session cookie.
// @Summary Create an account
// @Description Creates an account, returns a JWT, and sets the session cookie (__Host-auth_token in production, auth_token in development and on a server that only its own computer can open).
// @Tags Authentication
// @Accept json
// @Produce json
// @Param request body SignUpRequest true "Account details"
// @Success 201 {object} domain.AuthTokenResponse
// @Failure 400 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 409 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/auth/signup [post]
func (h *Handler) SignUp(c echo.Context) error {
	enabled := h.signupEnabled.Load()
	if h.signupProvider != nil {
		enabled = h.signupProvider()
	}
	if !enabled {
		return httperr.Status(c, http.StatusForbidden, "Account registration is disabled")
	}

	var req SignUpRequest
	if err := jsonbody.Decode(c, &req); err != nil {
		return jsonbody.Write(c, err, "Invalid request payload")
	}

	if req.Username == "" || req.Password == "" {
		return httperr.Status(c, http.StatusBadRequest, "Username and password are required")
	}

	if len([]byte(req.Password)) < 12 || len([]byte(req.Password)) > 72 {
		return httperr.Status(c, http.StatusBadRequest, "Password must be between 12 and 72 bytes")
	}

	ctx := c.Request().Context()
	res, err := h.authService.SignUp(ctx, domain.AuthSignUpRequest{
		Client:   clientInfo(c),
		Username: req.Username,
		Email:    req.Email,
		Password: req.Password,
	})
	if err != nil {
		if errors.Is(err, domain.ErrUserAlreadyExists) {
			return httperr.Status(c, http.StatusConflict, "Username or email is already registered")
		}
		var weak *domain.WeakPasswordError
		if errors.As(err, &weak) {
			return httperr.Status(c, http.StatusBadRequest, weak.Message)
		}
		if errors.Is(err, domain.ErrInvalidInput) {
			return httperr.Status(c, http.StatusBadRequest, "Invalid account details")
		}
		return httperr.FromError(c, err)
	}

	setAuthCookie(c, res.Token, h.secureCookie, h.sessionTTL)
	return c.JSON(http.StatusCreated, res)
}

// Login authenticates a user by email or username.
// @Summary Log in
// @Description Authenticates an account, returns a JWT, and sets the session cookie (__Host-auth_token in production, auth_token in development and on a server that only its own computer can open). An owner with a second factor also sends a code of the app or a recovery code: after a right password, 401 second_factor_required asks for it, 401 second_factor_invalid means wrong or used, and 429 second_factor_locked that only a recovery code works for now. previousSignIn in the answer is the account's sign-in before this one and the tries that failed since; it is absent at the first sign-in.
// @Tags Authentication
// @Accept json
// @Produce json
// @Param request body LoginRequest true "Credentials"
// @Success 200 {object} domain.AuthTokenResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/auth/login [post]
func (h *Handler) Login(c echo.Context) error {
	var req LoginRequest
	if err := jsonbody.Decode(c, &req); err != nil {
		return jsonbody.Write(c, err, "Invalid request body")
	}

	if req.Password == "" || (req.Email == "" && req.Username == "") {
		return httperr.Status(c, http.StatusBadRequest, "Missing validation credentials")
	}

	ctx := c.Request().Context()
	res, err := h.authService.Login(ctx, domain.AuthLoginRequest{
		Client:   clientInfo(c),
		Username: req.Username,
		Email:    req.Email,
		Password: req.Password,
		Code:     req.Code,
	})
	if err != nil {
		if errors.Is(err, domain.ErrInvalidCredentials) {
			return httperr.Status(c, http.StatusUnauthorized, "Invalid credentials")
		}
		if throttled(c, err) {
			return httperr.Status(c, http.StatusTooManyRequests, err.Error())
		}
		return respondSignInCode(c, err)
	}

	setAuthCookie(c, res.Token, h.secureCookie, h.sessionTTL)
	return c.JSON(http.StatusOK, res)
}

// GetMe returns the currently authenticated user's profile.
// @Summary Get current user
// @Tags Authentication
// @Produce json
// @Security BearerAuth
// @Success 200 {object} MeResponse
// @Failure 401 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/v1/me [get]
func (h *Handler) GetMe(c echo.Context) error {
	principal, ok := middleware.Principal(c)
	if !ok || principal.Username == "" {
		return httperr.Status(c, http.StatusUnauthorized, "Unauthorized session configuration")
	}

	ctx := c.Request().Context()
	userResp, err := h.authService.VerifySession(ctx, principal.Username)
	if err != nil {
		if errors.Is(err, domain.ErrUserNotFound) {
			return httperr.Status(c, http.StatusUnauthorized, "Session user is no longer active")
		}
		return httperr.FromError(c, err)
	}

	me := MeResponse{UserResponse: *userResp}
	if domain.ValidRole(principal.Role) {
		me.Role = principal.Role
		me.AuthMethod = "session"
		me.RunRequests = h.runApproval.MayRequestRuns(principal)
		if principal.APITokenID > 0 {
			me.AuthMethod = "api_token"
			me.TokenID = principal.APITokenID
			h.describeToken(ctx, principal, &me)
		}
		if len(principal.EnvironmentRoles) > 0 && h.environments != nil {
			environments, err := h.environments.ListEnvironments(ctx, principal.WorkspaceID)
			if err != nil {
				return httperr.FromError(c, err)
			}
			me.EnvironmentRoles = domain.NamedEnvironmentRoles(principal.EnvironmentRoles, environments)
		}
		if h.ownerFactor != nil && principal.Role == domain.RoleOwner && principal.APITokenID == 0 {
			state, err := h.ownerFactor.GetSecondFactor(ctx, principal.UserID, time.Now())
			if err != nil {
				return httperr.FromError(c, err)
			}
			me.SecondFactorSetupRequired = !state.Enabled
		}
	}

	return c.JSON(http.StatusOK, me)
}

// describeToken adds the name and expiry of the API token the request used. A
// lookup failure leaves them out: the rest of the answer is still true.
func (h *Handler) describeToken(ctx context.Context, principal domain.Principal, me *MeResponse) {
	if h.tokens == nil {
		return
	}
	token, err := h.tokens.GetAPIToken(ctx, principal.APITokenID, principal.UserID, principal.WorkspaceID)
	if err != nil {
		return
	}
	me.TokenName, me.ExpiresAt = token.Name, token.ExpiresAt
}

// Logout ends the current session: the session is revoked on the server, so a
// copy of the token stops working too, and the cookie is cleared.
// @Summary Log out
// @Description Revokes the session of the token sent (cookie or bearer) and clears the cookie. Succeeds even without a valid session. A request without a bearer token must come from the API's own origin or an allowed one.
// @Tags Authentication
// @Produce json
// @Success 200 {object} MessageResponse
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Failure 500 {object} httperr.Body
// @Router /api/auth/logout [post]
func (h *Handler) Logout(c echo.Context) error {
	clearAuthCookie(c, h.secureCookie)
	if err := h.authService.Logout(c.Request().Context(), h.sessionToken(c)); err != nil {
		return httperr.FromError(c, err)
	}
	return c.JSON(http.StatusOK, MessageResponse{Message: "Operation completed successfully"})
}

// sessionToken returns the login-session token of the request (bearer first,
// then cookie); API tokens are ignored.
func (h *Handler) sessionToken(c echo.Context) string {
	if value := middleware.BearerToken(c); value != "" && !strings.HasPrefix(value, "mch_pat_") {
		return value
	}
	if cookie, err := c.Cookie(middleware.SessionCookieName(h.secureCookie)); err == nil {
		return cookie.Value
	}
	return ""
}

// clientInfo is recorded with a new session.
func clientInfo(c echo.Context) domain.ClientInfo {
	return domain.ClientInfo{IP: c.RealIP(), UserAgent: c.Request().UserAgent()}
}

// SessionsResponse lists the caller's active sessions.
type SessionsResponse struct {
	Items []domain.Session `json:"items"`
}

// RevokedResponse reports how many sessions ended.
type RevokedResponse struct {
	Revoked int `json:"revoked"`
}

// PasswordChangeRequest changes the caller's password.
type PasswordChangeRequest struct {
	CurrentPassword string `json:"currentPassword"`
	NewPassword     string `json:"newPassword"`
	// RevokeTokens ends the caller's API tokens too; off by default.
	RevokeTokens bool `json:"revokeTokens,omitempty"`
}

// PasswordChangeResponse says what a password change left.
type PasswordChangeResponse struct {
	Message string `json:"message"`
	// RevokedTokens is how many API tokens this change ended.
	RevokedTokens int `json:"revokedTokens"`
	// LiveTokens is how many of the caller's API tokens still work.
	LiveTokens int `json:"liveTokens"`
}

// ListSessions returns the caller's active login sessions.
// @Summary List my sessions
// @Description The caller's active login sessions, newest first; "current" marks the one used for this request. Needs a login session (API tokens are refused).
// @Tags Authentication
// @Produce json
// @Security BearerAuth
// @Success 200 {object} SessionsResponse
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/sessions [get]
func (h *Handler) ListSessions(c echo.Context) error {
	sessions, err := h.authService.ListSessions(c.Request().Context(), principalOf(c))
	if err != nil {
		return respondError(c, err)
	}
	return c.JSON(http.StatusOK, SessionsResponse{Items: sessions})
}

// RevokeSession ends one of the caller's sessions.
// @Summary Revoke one of my sessions
// @Tags Authentication
// @Produce json
// @Security BearerAuth
// @Param id path string true "Session ID"
// @Success 200 {object} MessageResponse
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 404 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/sessions/{id} [delete]
func (h *Handler) RevokeSession(c echo.Context) error {
	principal := principalOf(c)
	id := c.Param("id")
	if err := h.authService.RevokeSession(c.Request().Context(), principal, id); err != nil {
		return respondError(c, err)
	}
	if id == principal.SessionID {
		clearAuthCookie(c, h.secureCookie)
	}
	return c.JSON(http.StatusOK, MessageResponse{Message: "Session revoked"})
}

// RevokeAllSessions ends every session of the caller, including this one.
// @Summary Log out everywhere
// @Description Revokes every login session of the caller, including the current one. API tokens are not affected.
// @Tags Authentication
// @Produce json
// @Security BearerAuth
// @Success 200 {object} RevokedResponse
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/sessions [delete]
func (h *Handler) RevokeAllSessions(c echo.Context) error {
	revoked, err := h.authService.RevokeAllSessions(c.Request().Context(), principalOf(c))
	if err != nil {
		return respondError(c, err)
	}
	clearAuthCookie(c, h.secureCookie)
	return c.JSON(http.StatusOK, RevokedResponse{Revoked: revoked})
}

// ChangePassword replaces the caller's password and ends all their sessions.
// @Summary Change my password
// @Description Checks the current password, stores the new one (12–72 bytes) and revokes every login session of the caller, including this one: log in again. API tokens stay valid unless revokeTokens is true; the answer counts those that still work.
// @Tags Authentication
// @Accept json
// @Produce json
// @Security BearerAuth
// @Param request body PasswordChangeRequest true "Current and new password, and whether to end the API tokens"
// @Success 200 {object} PasswordChangeResponse
// @Failure 400 {object} httperr.Body
// @Failure 401 {object} httperr.Body
// @Failure 403 {object} httperr.Body
// @Failure 413 {object} httperr.Body
// @Failure 415 {object} httperr.Body
// @Failure 429 {object} httperr.Body
// @Header 429 {integer} Retry-After "Seconds to wait before the next request"
// @Router /api/v1/me/password [post]
func (h *Handler) ChangePassword(c echo.Context) error {
	var req PasswordChangeRequest
	if err := jsonbody.Decode(c, &req); err != nil || req.CurrentPassword == "" || req.NewPassword == "" {
		return jsonbody.Write(c, err, "currentPassword and newPassword are required")
	}
	change, err := h.authService.ChangePassword(c.Request().Context(), principalOf(c), req.CurrentPassword, req.NewPassword, req.RevokeTokens)
	if throttled(c, err) {
		return httperr.Status(c, http.StatusTooManyRequests, err.Error())
	}
	if errors.Is(err, domain.ErrInvalidCredentials) {
		return httperr.Status(c, http.StatusForbidden, "the current password is incorrect")
	}
	if err != nil {
		return respondError(c, err)
	}
	clearAuthCookie(c, h.secureCookie)
	message := "Password changed; every session was ended, log in again"
	if change.LiveTokens > 0 {
		message += fmt.Sprintf(". API tokens that still work: %d", change.LiveTokens)
	}
	return c.JSON(http.StatusOK, PasswordChangeResponse{Message: message,
		RevokedTokens: change.RevokedTokens, LiveTokens: change.LiveTokens})
}

// throttled sets Retry-After for a throttled login (AUDIT S-09).
func throttled(c echo.Context, err error) bool {
	var limited *domain.ThrottledError
	if !errors.As(err, &limited) {
		return false
	}
	c.Response().Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(limited.RetryAfter.Seconds()))))
	return true
}

func principalOf(c echo.Context) domain.Principal {
	principal, _ := middleware.Principal(c)
	return principal
}

var errorMappings = []httperr.Mapping{
	httperr.Map(domain.ErrPermissionDenied, http.StatusForbidden, "a login session is required; API tokens cannot manage sessions or passwords"),
	httperr.Map(domain.ErrSessionNotFound, http.StatusNotFound, "session not found"),
}

// respondError writes err as an API error and logs unexpected ones.
func respondError(c echo.Context, err error) error {
	return httperr.FromError(c, err, errorMappings...)
}
