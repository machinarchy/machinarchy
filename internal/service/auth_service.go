package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
)

var _ domain.AuthService = (*authService)(nil)

type authService struct {
	userStore domain.UserStore
	sessions  domain.SessionStore
	keys      *sessionkey.Keyring
	tokenTTL  time.Duration
	now       func() time.Time
	// throttle counts failed logins (AUDIT S-09); nil disables it.
	throttle domain.LoginThrottleStore
	policy   domain.LoginThrottlePolicy
	// passwords makes an unknown user cost the same bcrypt time as a wrong
	// password (S-09).
	passwords *passwordChecker
	logger    *slog.Logger
	// factors holds the second factors (ADR-123); nil: nobody can have one.
	factors      domain.SecondFactorStore
	roles        WorkspaceRoles
	securityMail domain.SecurityMailer
}

// AuthOption configures the auth service.
type AuthOption func(*authService)

// WithLoginThrottle enables login throttling with store and policy.
func WithLoginThrottle(store domain.LoginThrottleStore, policy domain.LoginThrottlePolicy) AuthOption {
	return func(s *authService) { s.throttle, s.policy = store, policy }
}

// DefaultSessionTTL is a login session's lifetime when none is configured.
const DefaultSessionTTL = 24 * time.Hour

// NewAuthService creates the authentication service. Every login creates a
// server-side session in sessions (AUDIT S-08); its token is signed by keys.
func NewAuthService(userStore domain.UserStore, sessions domain.SessionStore, keys *sessionkey.Keyring, tokenTTL time.Duration, options ...AuthOption) (domain.AuthService, error) {
	if userStore == nil || sessions == nil || keys == nil {
		return nil, errors.New("auth service requires a user store, a session store and a signing keyring")
	}
	if tokenTTL <= 0 {
		tokenTTL = DefaultSessionTTL
	}
	passwords, err := newPasswordChecker(passwordCost)
	if err != nil {
		return nil, err
	}
	s := &authService{userStore: userStore, sessions: sessions, keys: keys, tokenTTL: tokenTTL, now: time.Now,
		passwords: passwords, logger: slog.Default()}
	for _, option := range options {
		option(s)
	}
	if s.throttle != nil {
		if err := s.policy.Validate(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func validPassword(password string) bool {
	return len([]byte(password)) >= 12 && len([]byte(password)) <= 72
}

func (s *authService) SignUp(ctx context.Context, req domain.AuthSignUpRequest) (*domain.AuthTokenResponse, error) {
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if !validUsername(req.Username) {
		return nil, fmt.Errorf("%w: username is required, at most 64 characters, without spaces or @", domain.ErrInvalidInput)
	}
	// An account needs no address; one that is given follows the rule of
	// invitations.
	if req.Email != "" {
		if _, err := normalizeInviteEmail(req.Email); err != nil {
			return nil, err
		}
	}
	if !validPassword(req.Password) {
		return nil, fmt.Errorf("%w: password must be between 12 and 72 bytes", domain.ErrInvalidInput)
	}

	if err := checkPasswordPolicy(req.Password, req.Username, req.Email); err != nil {
		return nil, err
	}

	hash, err := hashPassword(req.Password)
	if err != nil {
		return nil, fmt.Errorf("failed to process password hashing: %w", err)
	}

	user, err := s.userStore.CreateUser(ctx, req.Username, req.Email, hash)
	if err != nil {
		if errors.Is(err, domain.ErrUserAlreadyExists) {
			return nil, domain.ErrUserAlreadyExists
		}
		return nil, fmt.Errorf("create user: %w", err)
	}

	return s.startSession(ctx, user, req.Client)
}

// Login checks credentials (AUDIT S-09): an unknown account and a wrong
// password take the same bcrypt time and give the same error, and repeated
// failures per account and per client network are throttled. Only after a right
// password does the answer say that a code is needed.
func (s *authService) Login(ctx context.Context, req domain.AuthLoginRequest) (*domain.AuthTokenResponse, error) {
	var user *domain.User
	var err error

	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	req.Username = strings.ToLower(strings.TrimSpace(req.Username))
	identifier := req.Username
	if req.Email != "" {
		identifier = "email:" + req.Email
		user, err = s.userStore.GetUserByEmail(ctx, req.Email)
	} else {
		user, err = s.userStore.GetUserByUsername(ctx, req.Username)
	}
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return nil, fmt.Errorf("look up login account: %w", err)
		}
		user = nil
	}

	failure := domain.LoginFailure{Account: "name:" + identifier, Network: domain.ClientKey(req.Client.IP), SignIn: true}
	hash := ""
	if user != nil {
		failure.Account, failure.UserID, failure.WorkspaceID = userAccount(user.ID), user.ID, user.WorkspaceID
		hash = user.PasswordHash
	}
	release, err := s.admitLogin(ctx, failure.Account, failure.Network)
	if err != nil {
		return nil, err
	}
	defer release()
	ok, renew := s.passwords.matches(hash, req.Password)
	if !ok || user == nil {
		count := s.recordFailure(ctx, failure)
		if user == nil && count == 1 {
			// Unknown accounts have no workspace audit trail. Log the first
			// failure per name per window (the network throttle bounds the
			// names); never the submitted name or password.
			s.logger.Warn("failed login for an unknown account", "network", failure.Network)
		}
		return nil, domain.ErrInvalidCredentials
	}
	// Before the failures are forgotten: a wrong code is one of them.
	if err := s.checkSignInCode(ctx, user, failure.Network, req.Code); err != nil {
		return nil, err
	}
	s.resetFailures(ctx, failure.Account, failure.Network)
	if renew {
		s.renewPasswordHash(ctx, user, req.Password)
	}
	return s.startSession(ctx, user, req.Client)
}

// renewPasswordHash replaces a hash that is cheaper than new ones, now that the
// password is known. A failure is logged and does not stop the sign-in: the
// next one tries again.
func (s *authService) renewPasswordHash(ctx context.Context, user *domain.User, password string) {
	hash, err := hashPassword(password)
	if err == nil {
		err = s.userStore.RenewPasswordHash(ctx, user.ID, user.PasswordHash, hash)
	}
	if err != nil {
		s.logger.Warn("the password hash was not renewed", "user_id", user.ID, "error", err)
	}
}

// admitLogin refuses an attempt while the network, or the account over all
// networks, waits. It runs before the password is checked and counts the
// attempt until the returned release, so that guesses sent at once are bounded
// like guesses sent one after another. Call release after the failure, if any,
// is recorded.
func (s *authService) admitLogin(ctx context.Context, account, network string) (func(), error) {
	if s.throttle == nil {
		return func() {}, nil
	}
	now := s.now()
	until, err := s.throttle.AdmitLogin(ctx, account, network, s.policy, now)
	if err != nil {
		return nil, fmt.Errorf("check login throttle: %w", err)
	}
	if until.After(now) {
		return nil, &domain.ThrottledError{RetryAfter: until.Sub(now)}
	}
	return func() {
		// A client that has hung up must not leave its attempt counted.
		if err := s.throttle.ReleaseLogin(context.WithoutCancel(ctx), account, network, now); err != nil {
			s.logger.Warn("release login attempt", "error", err)
		}
	}, nil
}

// recordFailure counts a failure. A storage error is logged, not returned:
// the attempt has already failed either way. A client that hangs up does not
// stop the count.
func (s *authService) recordFailure(ctx context.Context, failure domain.LoginFailure) int {
	if s.throttle == nil {
		return 0
	}
	count, err := s.throttle.RecordLoginFailure(context.WithoutCancel(ctx), failure, s.policy, s.now())
	if err != nil {
		s.logger.Warn("record failed login", "error", err)
		return 0
	}
	return count
}

func (s *authService) resetFailures(ctx context.Context, account, network string) {
	if s.throttle == nil {
		return
	}
	if err := s.throttle.ResetLoginFailures(ctx, account, network); err != nil {
		s.logger.Warn("reset failed logins", "error", err)
	}
}

func (s *authService) VerifySession(ctx context.Context, username string) (*domain.UserResponse, error) {
	user, err := s.userStore.GetUserByUsername(ctx, strings.ToLower(strings.TrimSpace(username)))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, domain.ErrUserNotFound
		}
		return nil, fmt.Errorf("look up session user: %w", err)
	}

	return &domain.UserResponse{
		ID:       user.ID,
		Username: user.Username,
		Email:    user.Email,
	}, nil
}

func (s *authService) Logout(ctx context.Context, token string) error {
	if token == "" {
		return nil
	}
	claims, err := s.keys.Parse(token, s.tokenTTL, s.now())
	if err != nil {
		return nil //nolint:nilerr // an invalid token has no session to revoke
	}
	ctx = withActor(ctx, claims.UserID, claims.Username)
	err = s.sessions.RevokeSession(ctx, claims.SessionID, claims.UserID, domain.SessionRevokedLogout, s.now())
	if errors.Is(err, domain.ErrSessionNotFound) {
		return nil // already ended
	}
	return err
}

func (s *authService) ListSessions(ctx context.Context, principal domain.Principal) ([]domain.Session, error) {
	if err := requireSessionPrincipal(principal); err != nil {
		return nil, err
	}
	sessions, err := s.sessions.ListSessions(ctx, principal.UserID, s.now())
	if err != nil {
		return nil, err
	}
	for i := range sessions {
		sessions[i].Current = sessions[i].ID == principal.SessionID
		sessions[i].Client = domain.ClientName(sessions[i].UserAgent)
	}
	return sessions, nil
}

func (s *authService) RevokeSession(ctx context.Context, principal domain.Principal, sessionID string) error {
	if err := requireSessionPrincipal(principal); err != nil {
		return err
	}
	return s.sessions.RevokeSession(ctx, sessionID, principal.UserID, domain.SessionRevokedByUser, s.now())
}

func (s *authService) RevokeAllSessions(ctx context.Context, principal domain.Principal) (int, error) {
	if err := requireSessionPrincipal(principal); err != nil {
		return 0, err
	}
	return s.sessions.RevokeUserSessions(ctx, principal.UserID, domain.SessionRevokedAll, s.now())
}

func (s *authService) ChangePassword(ctx context.Context, principal domain.Principal, currentPassword, newPassword string, revokeTokens bool) (domain.PasswordChange, error) {
	var none domain.PasswordChange
	if err := requireSessionPrincipal(principal); err != nil {
		return none, err
	}
	if !validPassword(newPassword) {
		return none, fmt.Errorf("%w: the new password must be between 12 and 72 bytes", domain.ErrInvalidInput)
	}
	if newPassword == currentPassword {
		return none, fmt.Errorf("%w: the new password must differ from the current one", domain.ErrInvalidInput)
	}
	user, err := s.userStore.GetUserByUsername(ctx, principal.Username)
	if err != nil || user.ID != principal.UserID {
		return none, domain.ErrInvalidCredentials
	}
	if err := checkPasswordPolicy(newPassword, user.Username, user.Email); err != nil {
		return none, err
	}
	if err := s.checkOwnPassword(ctx, user, currentPassword); err != nil {
		return none, err
	}
	hash, err := hashPassword(newPassword)
	if err != nil {
		return none, fmt.Errorf("hash new password: %w", err)
	}
	return s.sessions.ChangePassword(ctx, principal.UserID, hash, revokeTokens, s.now())
}

// requireSessionPrincipal admits a human login session: API tokens manage
// neither sessions nor passwords.
func requireSessionPrincipal(principal domain.Principal) error {
	if principal.UserID <= 0 || principal.APITokenID != 0 || principal.SessionID == "" {
		return domain.ErrPermissionDenied
	}
	return nil
}

func withActor(ctx context.Context, userID int, username string) context.Context {
	if _, ok := domain.AuditActorFrom(ctx); ok {
		return ctx
	}
	return domain.WithAuditActor(ctx, domain.AuditActor{UserID: userID, Username: username, Source: "api"})
}

// startSession records a session and returns its signed token.
func (s *authService) startSession(ctx context.Context, user *domain.User, client domain.ClientInfo) (*domain.AuthTokenResponse, error) {
	if user == nil || user.WorkspaceID <= 0 {
		return nil, errors.New("cannot create a session for a user without a workspace")
	}
	sessionID, err := domain.NewSessionID()
	if err != nil {
		return nil, err
	}
	// Whole seconds: the JWT carries seconds, so the token and its session
	// expire at the same instant.
	now := s.now().UTC().Truncate(time.Second)
	expires := now.Add(s.tokenTTL)
	previous, err := s.sessions.CreateSession(ctx, domain.Session{ID: sessionID, UserID: user.ID, WorkspaceID: user.WorkspaceID,
		CreatedAt: now, ExpiresAt: expires, UserAgent: client.UserAgent, ClientIP: client.IP})
	if err != nil {
		return nil, fmt.Errorf("record session: %w", err)
	}
	claims := &domain.JWTCustomClaims{
		UserID:      user.ID,
		WorkspaceID: user.WorkspaceID,
		Username:    user.Username,
		SessionID:   sessionID,
		RegisteredClaims: jwt.RegisteredClaims{
			Issuer:    "machinarchy",
			Subject:   fmt.Sprintf("%d", user.ID),
			IssuedAt:  jwt.NewNumericDate(now),
			NotBefore: jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(expires),
		},
	}
	signedToken, err := s.keys.Sign(claims)
	if err != nil {
		return nil, err
	}

	return &domain.AuthTokenResponse{
		Token: signedToken,
		User: domain.UserResponse{
			ID:       user.ID,
			Username: user.Username,
			Email:    user.Email,
		},
		PreviousSignIn: previous,
	}, nil
}
