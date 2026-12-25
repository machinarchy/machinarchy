package service

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const maxEmailLength = 320

type invitationService struct {
	store     domain.InvitationStore
	users     domain.UserStore
	mailer    domain.Mailer // nil when mail is not configured
	serverURL string
	now       func() time.Time
	// hash is bcrypt; tests count its calls.
	hash func(password []byte, cost int) ([]byte, error)
	// throttle counts refused tokens per client network; nil disables it.
	throttle domain.LoginThrottleStore
	policy   domain.LoginThrottlePolicy
}

// InvitationOption customizes the invitation service.
type InvitationOption func(*invitationService)

// WithInvitationThrottle limits the refused tokens of one client network to
// policy.IPMaxFailures per policy.Window. They are counted apart from failed
// logins, so neither keeps the other waiting.
func WithInvitationThrottle(store domain.LoginThrottleStore, policy domain.LoginThrottlePolicy) InvitationOption {
	// The network takes the place of the account, and only one limit holds:
	// no delay before it, and none over all networks.
	policy.FreeFailures, policy.AccountMaxFailures = policy.IPMaxFailures, policy.IPMaxFailures
	return func(s *invitationService) { s.throttle, s.policy = store, policy }
}

var _ domain.InvitationService = (*invitationService)(nil)

// NewInvitationService creates the invitation service. mailer may be nil: the
// owner-facing calls then fail with ErrMailNotConfigured for Invite only.
func NewInvitationService(store domain.InvitationStore, users domain.UserStore, mailer domain.Mailer, serverURL string, options ...InvitationOption) (domain.InvitationService, error) {
	if store == nil || users == nil {
		return nil, errors.New("invitation service requires an invitation store and a user store")
	}
	s := &invitationService{store: store, users: users, mailer: mailer, serverURL: serverURL, now: time.Now, hash: bcrypt.GenerateFromPassword}
	for _, option := range options {
		option(s)
	}
	return s, nil
}

// HashInvitationToken is the stored form of a token: lowercase hex SHA-256.
func HashInvitationToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newInvitationToken() (string, error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", fmt.Errorf("generate invitation token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(raw[:]), nil
}

func (s *invitationService) Invite(ctx context.Context, principal domain.Principal, request domain.InvitationRequest) (*domain.Invitation, error) {
	if ctx == nil {
		return nil, errors.New("invitation context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	if s.mailer == nil {
		return nil, domain.ErrMailNotConfigured
	}
	email, err := normalizeInviteEmail(request.Email)
	if err != nil {
		return nil, err
	}
	if request.Role != domain.RoleOperator && request.Role != domain.RoleReader {
		return nil, fmt.Errorf("%w: an invitation role must be operator or reader", domain.ErrInvalidInput)
	}
	expires := s.now().UTC().Add(domain.InvitationTTL)

	// The answer is the same for an address that already has an account, so the
	// call does not reveal which addresses are registered. Nothing is sent.
	if existing, err := s.users.GetUserByEmail(ctx, email); err == nil && existing != nil {
		slog.Info("audit", "event", "member.invite_skipped", "actor_user_id", principal.UserID,
			"workspace_id", principal.WorkspaceID, "reason", "account_exists")
		return &domain.Invitation{Email: email, Role: request.Role, CreatedAt: s.now().UTC(), ExpiresAt: expires}, nil
	} else if err != nil && !errors.Is(err, sql.ErrNoRows) && !errors.Is(err, domain.ErrUserNotFound) {
		return nil, fmt.Errorf("look up invited email: %w", err)
	}

	token, err := newInvitationToken()
	if err != nil {
		return nil, err
	}
	invitation, err := s.store.CreateInvitation(ctx, domain.NewInvitation{
		WorkspaceID: principal.WorkspaceID, Email: email, Role: request.Role,
		InvitedBy: principal.UserID, TokenHash: HashInvitationToken(token), ExpiresAt: expires,
	})
	if err != nil {
		return nil, err
	}
	if err := s.mailer.SendInvitation(ctx, email, domain.InvitationMail{
		ServerURL: s.serverURL, Token: token, Role: request.Role, InvitedBy: principal.Username, ExpiresAt: invitation.ExpiresAt,
	}); errors.Is(err, domain.ErrMailUnconfirmed) {
		slog.Warn("invitation email may have been sent; the invitation stays", "invitation_id", invitation.ID, "error", err)
		return nil, domain.ErrMailUnconfirmed
	} else if err != nil {
		// An invitation nobody received must not stay valid.
		if revokeErr := s.store.RevokeInvitation(context.WithoutCancel(ctx), principal.WorkspaceID, invitation.ID); revokeErr != nil {
			slog.Error("revoke undelivered invitation", "invitation_id", invitation.ID, "error", revokeErr)
		}
		slog.Error("send invitation email", "invitation_id", invitation.ID, "error", err)
		if errors.Is(err, domain.ErrInvalidInput) {
			return nil, err
		}
		return nil, domain.ErrMailFailed
	}
	invitation.ID = 0 // same shape as the "account exists" answer; owners find ids with List
	return invitation, nil
}

func normalizeInviteEmail(value string) (string, error) {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || len(value) > maxEmailLength || strings.ContainsAny(value, "\r\n<>\"") {
		return "", fmt.Errorf("%w: a plain email address is required", domain.ErrInvalidInput)
	}
	addr, err := mail.ParseAddress(value)
	if err != nil || addr.Name != "" || addr.Address != value {
		return "", fmt.Errorf("%w: a plain email address is required", domain.ErrInvalidInput)
	}
	return value, nil
}

func (s *invitationService) List(ctx context.Context, principal domain.Principal) ([]domain.Invitation, error) {
	if ctx == nil {
		return nil, errors.New("invitation context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	return s.store.ListInvitations(ctx, principal.WorkspaceID)
}

func (s *invitationService) Revoke(ctx context.Context, principal domain.Principal, id int) error {
	if ctx == nil {
		return errors.New("invitation context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return err
	}
	if id <= 0 {
		return fmt.Errorf("%w: invitation ID must be positive", domain.ErrInvalidInput)
	}
	return s.store.RevokeInvitation(ctx, principal.WorkspaceID, id)
}

// Accept looks at the token before it hashes the password, so that a call
// without a valid token stays cheap. The store checks the token again when it
// consumes it.
func (s *invitationService) Accept(ctx context.Context, clientIP, token, username, password string) (*domain.User, error) {
	if ctx == nil {
		return nil, errors.New("invitation context is required")
	}
	release, err := s.admitAccept(ctx, clientIP)
	if err != nil {
		return nil, err
	}
	defer release()
	user, err := s.accept(ctx, token, username, password)
	// A taken name counts too: it has cost a password hash and leaves the
	// token valid.
	if errors.Is(err, domain.ErrInvitationInvalid) || errors.Is(err, domain.ErrUserAlreadyExists) {
		s.recordRefusedAccept(ctx, clientIP)
	}
	return user, err
}

func (s *invitationService) accept(ctx context.Context, token, username, password string) (*domain.User, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if token == "" || len(token) > 256 {
		return nil, domain.ErrInvitationInvalid
	}
	if !validUsername(username) || !validPassword(password) {
		return nil, fmt.Errorf("%w: username is required (no spaces or @) and password must be between 12 and 72 bytes", domain.ErrInvalidInput)
	}
	if err := checkPasswordPolicy(password, username); err != nil {
		return nil, err
	}
	tokenHash := HashInvitationToken(token)
	if err := s.store.CheckInvitation(ctx, tokenHash, s.now()); err != nil {
		return nil, err
	}
	hash, err := s.hash([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	return s.store.AcceptInvitation(ctx, tokenHash, username, string(hash), s.now())
}

// acceptSubject is what refused tokens of a client network are counted under.
// The prefix keeps it apart from the subjects of logins.
func acceptSubject(clientIP string) string {
	return "invite-from:" + domain.ClientKey(clientIP)
}

// admitAccept refuses an attempt while its network waits, and counts it until
// the returned release, so that attempts sent at once are bounded too.
func (s *invitationService) admitAccept(ctx context.Context, clientIP string) (func(), error) {
	if s.throttle == nil {
		return func() {}, nil
	}
	now, subject := s.now(), acceptSubject(clientIP)
	until, err := s.throttle.AdmitLogin(ctx, subject, "", s.policy, now)
	if err != nil {
		return nil, fmt.Errorf("check invitation throttle: %w", err)
	}
	if until.After(now) {
		return nil, &domain.ThrottledError{RetryAfter: until.Sub(now)}
	}
	return func() {
		// A client that has hung up must not leave its attempt counted.
		if err := s.throttle.ReleaseLogin(context.WithoutCancel(ctx), subject, "", now); err != nil {
			slog.Warn("release invitation attempt", "error", err)
		}
	}, nil
}

// recordRefusedAccept counts a refused token. A storage error is logged, not
// returned: the attempt has already failed either way.
func (s *invitationService) recordRefusedAccept(ctx context.Context, clientIP string) {
	if s.throttle == nil {
		return
	}
	failure := domain.LoginFailure{Account: acceptSubject(clientIP)}
	if _, err := s.throttle.RecordLoginFailure(context.WithoutCancel(ctx), failure, s.policy, s.now()); err != nil {
		slog.Warn("record refused invitation", "error", err)
	}
}

func (s *invitationService) AddMember(ctx context.Context, principal domain.Principal, username, email string, role domain.Role) (*domain.MemberLink, error) {
	if ctx == nil {
		return nil, errors.New("add member context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	username = strings.ToLower(strings.TrimSpace(username))
	if !validUsername(username) {
		return nil, fmt.Errorf("%w: username is required (up to 64 characters, no spaces or @)", domain.ErrInvalidInput)
	}
	if role != domain.RoleOperator && role != domain.RoleReader {
		return nil, fmt.Errorf("%w: an added member's role must be operator or reader", domain.ErrInvalidInput)
	}
	if strings.TrimSpace(email) != "" {
		var err error
		if email, err = normalizeInviteEmail(email); err != nil {
			return nil, err
		}
	} else {
		email = ""
	}
	token, err := newInvitationToken()
	if err != nil {
		return nil, err
	}
	expires := s.now().UTC().Add(domain.ActivationTTL)
	user, err := s.store.AddMember(ctx, domain.NewMember{
		WorkspaceID: principal.WorkspaceID, Username: username, Email: email, Role: role,
		CreatedBy: principal.UserID, TokenHash: HashInvitationToken(token), ExpiresAt: expires,
	})
	if err != nil {
		return nil, err
	}
	return &domain.MemberLink{UserID: user.ID, Username: user.Username, Role: user.Role, Token: token, ExpiresAt: expires}, nil
}

func (s *invitationService) ReissueLink(ctx context.Context, principal domain.Principal, userID int) (*domain.MemberLink, error) {
	if ctx == nil {
		return nil, errors.New("reissue link context is required")
	}
	if err := authorizeMemberAdmin(principal); err != nil {
		return nil, err
	}
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user ID must be positive", domain.ErrInvalidInput)
	}
	token, err := newInvitationToken()
	if err != nil {
		return nil, err
	}
	expires := s.now().UTC().Add(domain.ActivationTTL)
	if err := s.store.ReissueMemberLink(ctx, principal.WorkspaceID, userID, principal.UserID, HashInvitationToken(token), expires); err != nil {
		return nil, err
	}
	return &domain.MemberLink{UserID: userID, Token: token, ExpiresAt: expires}, nil
}

func validUsername(username string) bool {
	return username != "" && len(username) <= 64 && !strings.ContainsAny(username, " \t\r\n@")
}
