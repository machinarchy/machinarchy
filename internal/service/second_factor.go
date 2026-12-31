package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// securityMailTimeout is how long a request may wait for a security mail.
const securityMailTimeout = 5 * time.Second

// WithSecondFactor lets people set up a second factor (ADR-123). mailer may be
// nil: then they are told nothing, and the audit trail still has it.
func WithSecondFactor(store domain.SecondFactorStore, roles WorkspaceRoles, mailer domain.SecurityMailer) AuthOption {
	return func(s *authService) { s.factors, s.roles, s.securityMail = store, roles, mailer }
}

// WorkspaceRoles tells whether an account is an owner.
type WorkspaceRoles interface {
	GetWorkspaceRole(ctx context.Context, userID int, workspaceID domain.WorkspaceID) (domain.Role, error)
}

// checkSignInCode asks an owner who has a second factor for a code. Others may
// have set one up in advance and are not asked (ADR-123 §1).
func (s *authService) checkSignInCode(ctx context.Context, user *domain.User, network, code string) error {
	if s.factors == nil {
		return nil
	}
	state, err := s.factors.GetSecondFactor(ctx, user.ID, s.now())
	if err != nil {
		return fmt.Errorf("look up second factor: %w", err)
	}
	if !state.Enabled {
		return nil
	}
	role, err := s.roles.GetWorkspaceRole(ctx, user.ID, user.WorkspaceID)
	if err != nil {
		return fmt.Errorf("look up role at sign-in: %w", err)
	}
	if role != domain.RoleOwner {
		return nil
	}
	return s.spendCode(ctx, user, network, code, domain.SecondFactorForSignIn)
}

// ErrNoticeNotSent says that only the mail about a change failed.
var ErrNoticeNotSent = errors.New("the security mail was not sent")

var errSecondFactorUnavailable = errors.New("this server has no store for second factors")

// ownAccount returns the account of a login session.
func (s *authService) ownAccount(ctx context.Context, principal domain.Principal) (*domain.User, error) {
	if err := requireSessionPrincipal(principal); err != nil {
		return nil, err
	}
	if s.factors == nil {
		return nil, errSecondFactorUnavailable
	}
	user, err := s.userStore.GetUserByUsername(ctx, principal.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrInvalidCredentials
	}
	if err != nil {
		return nil, fmt.Errorf("look up own account: %w", err)
	}
	if user.ID != principal.UserID {
		return nil, domain.ErrInvalidCredentials
	}
	return user, nil
}

// checkOwnPassword compares the password of a signed-in person. A wrong one is
// a password guess: it counts like a failed login (S-09).
func (s *authService) checkOwnPassword(ctx context.Context, user *domain.User, password string) error {
	account := userAccount(user.ID)
	release, err := s.admitLogin(ctx, account, "")
	if err != nil {
		return err
	}
	defer release()
	if ok, _ := s.passwords.matches(user.PasswordHash, password); !ok {
		s.recordFailure(ctx, domain.LoginFailure{Account: account, UserID: user.ID, WorkspaceID: user.WorkspaceID})
		return domain.ErrInvalidCredentials
	}
	return nil
}

func userAccount(userID int) string { return fmt.Sprintf("user:%d", userID) }

// spendCode uses up a code of the app or a recovery code. A wrong one counts
// like a failed login, from network. The count goes on when the client hangs up.
func (s *authService) spendCode(ctx context.Context, user *domain.User, network, text string, use domain.SecondFactorUse) error {
	if text == "" {
		return domain.ErrSecondFactorRequired
	}
	ctx = context.WithoutCancel(ctx)
	code := domain.ParseSecondFactorCode(text)
	var err error
	switch {
	case code.TOTP != "":
		var stopped bool
		if stopped, err = s.factors.UseCode(ctx, user.ID, code.TOTP, s.now()); stopped {
			s.tell(ctx, user, domain.SecurityNotice{Event: domain.SecurityCodesStopped})
		}
	case code.RecoveryHash != "":
		var left int
		if left, err = s.factors.UseRecoveryCode(ctx, user.ID, code.RecoveryHash, use, s.now()); err == nil {
			s.tell(ctx, user, domain.SecurityNotice{Event: domain.SecurityRecoveryCodeUsed, RecoveryCodesLeft: left})
		}
	default:
		err = domain.ErrWrongCode
	}
	if errors.Is(err, domain.ErrWrongCode) {
		s.recordFailure(ctx, domain.LoginFailure{Account: userAccount(user.ID), UserID: user.ID, WorkspaceID: user.WorkspaceID,
			Network: network, Reason: domain.LoginFailedWrongCode, SignIn: use == domain.SecondFactorForSignIn})
	}
	return err
}

// SpendFreshCode implements domain.FreshCodes. A recovery code is refused
// without a look at it, so it tells nobody whether the code is one.
func (s *authService) SpendFreshCode(ctx context.Context, principal domain.Principal, use domain.SecondFactorUse) error {
	user, err := s.ownAccount(ctx, principal)
	if err != nil {
		return err
	}
	state, err := s.factors.GetSecondFactor(ctx, user.ID, s.now())
	if err != nil {
		return fmt.Errorf("look up second factor: %w", err)
	}
	if !state.Enabled {
		return domain.ErrFreshCodeNeedsFactor
	}
	text := domain.FreshCodeFrom(ctx)
	if text == "" {
		return domain.ErrFreshCodeRequired
	}
	if domain.ParseSecondFactorCode(text).RecoveryHash != "" {
		return domain.ErrRecoveryCodeNotFresh
	}
	return s.spendCode(ctx, user, "", text, use)
}

// tell mails the person about their own account. It never fails the request: the
// change has been made, and the audit trail has it.
func (s *authService) tell(ctx context.Context, user *domain.User, notice domain.SecurityNotice) {
	notice.Username, notice.At = user.Username, s.now().UTC()
	if err := SendSecurityNotice(ctx, s.securityMail, user.Email, notice); err != nil {
		s.logger.Warn("a security mail was not sent", "user_id", user.ID, "event", string(notice.Event), "error", err)
	}
}

// TellPrepareConfirmed implements domain.ConfirmationNotices.
func (s *authService) TellPrepareConfirmed(ctx context.Context, principal domain.Principal, run string, hosts []string) {
	user, err := s.ownAccount(context.WithoutCancel(ctx), principal)
	if err != nil {
		s.logger.Warn("a security mail was not sent", "user_id", principal.UserID, "event", string(domain.SecurityPrepareConfirmed), "error", err)
		return
	}
	s.tell(ctx, user, domain.SecurityNotice{Event: domain.SecurityPrepareConfirmed, Run: run, Hosts: hosts})
}

// SendSecurityNotice mails notice when there is a mailer and an address.
func SendSecurityNotice(ctx context.Context, mailer domain.SecurityMailer, email string, notice domain.SecurityNotice) error {
	if mailer == nil || email == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), securityMailTimeout)
	defer cancel()
	if err := mailer.SendSecurityNotice(ctx, email, notice); err != nil {
		return fmt.Errorf("%w: %w", ErrNoticeNotSent, err)
	}
	return nil
}

// SecondFactor implements domain.SecondFactorService.
func (s *authService) SecondFactor(ctx context.Context, principal domain.Principal) (domain.SecondFactorState, error) {
	user, err := s.ownAccount(ctx, principal)
	if err != nil {
		return domain.SecondFactorState{}, err
	}
	return s.factors.GetSecondFactor(ctx, user.ID, s.now())
}

// StartSecondFactor implements domain.SecondFactorService.
func (s *authService) StartSecondFactor(ctx context.Context, principal domain.Principal, password, code string) (*domain.SecondFactorSetup, error) {
	user, err := s.ownAccount(ctx, principal)
	if err != nil {
		return nil, err
	}
	if err := s.checkOwnPassword(ctx, user, password); err != nil {
		return nil, err
	}
	state, err := s.factors.GetSecondFactor(ctx, user.ID, s.now())
	if err != nil {
		return nil, err
	}
	if state.Enabled {
		if err := s.spendCode(ctx, user, "", code, domain.SecondFactorForSetup); err != nil {
			return nil, err
		}
	}
	key, err := domain.NewTOTPKey()
	if err != nil {
		return nil, err
	}
	now := s.now()
	setup := &domain.SecondFactorSetup{Key: domain.TOTPKeyText(key), URI: domain.TOTPKeyURI(key, user.Username),
		ExpiresAt: now.Add(domain.SecondFactorSetupTTL).UTC()}
	if err := s.factors.StartSecondFactor(ctx, domain.PendingSecondFactor{UserID: user.ID, WorkspaceID: user.WorkspaceID,
		SessionID: principal.SessionID, Key: key, Replaces: state.Enabled, ExpiresAt: setup.ExpiresAt}, now); err != nil {
		return nil, err
	}
	return setup, nil
}

// ConfirmSecondFactor implements domain.SecondFactorService.
func (s *authService) ConfirmSecondFactor(ctx context.Context, principal domain.Principal, code string) ([]string, error) {
	user, err := s.ownAccount(ctx, principal)
	if err != nil {
		return nil, err
	}
	before, err := s.factors.GetSecondFactor(ctx, user.ID, s.now())
	if err != nil {
		return nil, err
	}
	codes, err := domain.NewRecoveryCodes()
	if err != nil {
		return nil, err
	}
	hashes := make([]string, len(codes))
	for i, recovery := range codes {
		hashes[i] = domain.ParseSecondFactorCode(recovery).RecoveryHash
	}
	// A wrong code here is no guess at anything: the session that sends it was
	// shown the key.
	if err := s.factors.ConfirmSecondFactor(ctx, user.ID, principal.SessionID, domain.ParseSecondFactorCode(code).TOTP, hashes, s.now()); err != nil {
		return nil, err
	}
	event := domain.SecurityFactorSet
	if before.Enabled {
		event = domain.SecurityFactorReplaced
	}
	s.tell(ctx, user, domain.SecurityNotice{Event: event})
	return codes, nil
}

// RemoveSecondFactor implements domain.SecondFactorService.
func (s *authService) RemoveSecondFactor(ctx context.Context, principal domain.Principal, password, code string) error {
	user, err := s.ownAccount(ctx, principal)
	if err != nil {
		return err
	}
	if err := s.checkOwnPassword(ctx, user, password); err != nil {
		return err
	}
	if state, err := s.factors.GetSecondFactor(ctx, user.ID, s.now()); err != nil {
		return err
	} else if !state.Enabled {
		return domain.ErrNoSecondFactor
	}
	if err := s.spendCode(ctx, user, "", code, domain.SecondFactorForRemove); err != nil {
		return err
	}
	if err := s.factors.RemoveSecondFactor(ctx, domain.SecondFactorRemoval{WorkspaceID: user.WorkspaceID, UserID: user.ID,
		By: domain.SecondFactorRemovedBySelf}, s.now()); err != nil {
		return err
	}
	s.tell(ctx, user, domain.SecurityNotice{Event: domain.SecurityFactorRemoved})
	return nil
}

// RemoveMemberSecondFactor implements domain.SecondFactorService.
func (s *authService) RemoveMemberSecondFactor(ctx context.Context, principal domain.Principal, userID int) error {
	if err := authorizeMemberAdmin(principal); err != nil {
		return err
	}
	if _, err := s.ownAccount(ctx, principal); err != nil {
		return err
	}
	// The own one needs the password and a code.
	if userID <= 0 || userID == principal.UserID {
		return fmt.Errorf("%w: this removes the second factor of another member; remove your own in your account, with your password and a code", domain.ErrInvalidInput)
	}
	members, err := s.userStore.ListWorkspaceMembers(ctx, principal.WorkspaceID)
	if err != nil {
		return err
	}
	for _, member := range members {
		if member.UserID != userID {
			continue
		}
		state, err := s.factors.GetSecondFactor(ctx, userID, s.now())
		if err != nil {
			return err
		}
		if !state.Enabled {
			return domain.ErrNoSecondFactor
		}
		if err := s.SpendFreshCode(ctx, principal, domain.SecondFactorForMemberFactor); err != nil {
			return err
		}
		if err := s.factors.RemoveSecondFactor(ctx, domain.SecondFactorRemoval{WorkspaceID: principal.WorkspaceID, UserID: userID,
			By: domain.SecondFactorRemovedByOwner, EndSessions: true}, s.now()); err != nil {
			return err
		}
		s.tell(ctx, &domain.User{ID: userID, Username: member.Username, Email: member.Email},
			domain.SecurityNotice{Event: domain.SecurityFactorRemovedOwner, By: principal.Username})
		return nil
	}
	return domain.ErrUserNotFound
}

// ResetSecondFactor removes the second factor of username for the server
// command, which needs no session: whoever can run it controls the server.
func ResetSecondFactor(ctx context.Context, users domain.UserStore, factors domain.SecondFactorStore, mailer domain.SecurityMailer, username string) (*domain.User, error) {
	user, err := users.GetUserByUsername(ctx, username)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, domain.ErrUserNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("look up account: %w", err)
	}
	now := time.Now()
	ctx = domain.WithAuditActor(ctx, domain.AuditActor{Username: "server command", Source: "reset-second-factor"})
	if err := factors.RemoveSecondFactor(ctx, domain.SecondFactorRemoval{WorkspaceID: user.WorkspaceID, UserID: user.ID,
		By: domain.SecondFactorRemovedByCommand, EndSessions: true}, now); err != nil {
		return user, err
	}
	return user, SendSecurityNotice(ctx, mailer, user.Email, domain.SecurityNotice{Event: domain.SecurityFactorReset, Username: user.Username, At: now.UTC()})
}
