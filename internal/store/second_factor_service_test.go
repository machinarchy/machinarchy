package store_test

import (
	"context"
	"encoding/base32"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
	"github.com/machinarchy/machinarchy/internal/service"
)

// noticeBox is a mailer that keeps what it was told.
type noticeBox struct {
	mu   sync.Mutex
	sent []domain.SecurityNotice
	to   []string
	fail error
}

func (b *noticeBox) SendSecurityNotice(_ context.Context, to string, notice domain.SecurityNotice) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.sent, b.to = append(b.sent, notice), append(b.to, to)
	return b.fail
}

// events returns what was sent since the last call.
func (b *noticeBox) events() []domain.SecurityEvent {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []domain.SecurityEvent
	for _, notice := range b.sent {
		out = append(out, notice.Event)
	}
	b.sent, b.to = nil, nil
	return out
}

const factorPassword = "quiet-orchard-lantern-47"

// factorService is the auth service over the fixture's store with accounts that
// have a password and a session.
type factorService struct {
	setupCode string // the code of the last setUp, which is used up
	*fixture
	domain.AuthService
	mail *noticeBox
}

func newFactorService(t *testing.T, f *fixture) *factorService {
	t.Helper()
	keys, err := sessionkey.New(strings.Repeat("k", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	mail := &noticeBox{}
	auth, err := service.NewAuthService(f.stores.Users, f.stores.Sessions, keys, 0,
		service.WithLoginThrottle(f.stores.LoginThrottle, domain.DefaultLoginThrottlePolicy()),
		service.WithSecondFactor(f.stores.SecondFactors, f.stores.Access, mail))
	if err != nil {
		t.Fatal(err)
	}
	return &factorService{fixture: f, AuthService: auth, mail: mail}
}

func (s *factorService) person(t *testing.T, name string, role domain.Role) domain.Principal {
	t.Helper()
	user := s.member(t, name, role)
	hash, err := bcrypt.GenerateFromPassword([]byte(factorPassword), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.stores.Users.RenewPasswordHash(context.Background(), user.ID, user.PasswordHash, string(hash)); err != nil {
		t.Fatal(err)
	}
	return domain.Principal{UserID: user.ID, Username: name, WorkspaceID: user.WorkspaceID, Role: role, SessionID: s.sessionOf(t, user, time.Now())}
}

// code is the code offset steps from now for the key as the person sees it.
func code(t *testing.T, key string, offset int64) string {
	t.Helper()
	raw, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ReplaceAll(key, " ", ""))
	if err != nil {
		t.Fatal(err)
	}
	return domain.TOTPCode(raw, domain.TOTPStep(time.Now())+offset)
}

func (s *factorService) setUp(t *testing.T, p domain.Principal) (key string, recovery []string) {
	t.Helper()
	setup, err := s.StartSecondFactor(context.Background(), p, factorPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	s.setupCode = code(t, setup.Key, 0)
	recovery, err = s.ConfirmSecondFactor(context.Background(), p, s.setupCode)
	if err != nil {
		t.Fatal(err)
	}
	return setup.Key, recovery
}

func (s *factorService) works(p domain.Principal) bool {
	return s.sessionWorks(&domain.User{ID: p.UserID, WorkspaceID: p.WorkspaceID}, p.SessionID, time.Now())
}

func wantErr(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("%s: %v, want %v", what, err, want)
	}
}

func (s *factorService) wantMail(t *testing.T, want ...domain.SecurityEvent) {
	t.Helper()
	if got := s.mail.events(); !slices.Equal(got, want) {
		t.Fatalf("mails %v, want %v", got, want)
	}
}

func testSecondFactorServiceSetup(t *testing.T, f *fixture) {
	ctx := context.Background()
	s := newFactorService(t, f)
	p := s.person(t, "ada", domain.RoleOwner)

	// Negative first: nothing of this may leave a factor or a setup.
	token := p
	token.APITokenID, token.SessionID = 7, ""
	_, err := s.StartSecondFactor(ctx, token, factorPassword, "")
	wantErr(t, "API token", err, domain.ErrPermissionDenied)
	_, err = s.SecondFactor(ctx, token)
	wantErr(t, "API token reading", err, domain.ErrPermissionDenied)
	_, err = s.StartSecondFactor(ctx, p, "wrong-password-guess", "")
	wantErr(t, "wrong password", err, domain.ErrInvalidCredentials)
	_, err = s.ConfirmSecondFactor(ctx, p, "123456")
	wantErr(t, "no setup", err, domain.ErrSecondFactorSetupExpired)
	wantErr(t, "remove without one", s.RemoveSecondFactor(ctx, p, factorPassword, "123456"), domain.ErrNoSecondFactor)

	setup, err := s.StartSecondFactor(ctx, p, factorPassword, "")
	if err != nil {
		t.Fatal(err)
	}
	if state, err := s.SecondFactor(ctx, p); err != nil || state.Enabled {
		t.Fatalf("on before the first code: %+v, %v", state, err)
	}
	for _, wrong := range []string{"", "abc", code(t, setup.Key, 40)} {
		_, err = s.ConfirmSecondFactor(ctx, p, wrong)
		wantErr(t, "wrong first code", err, domain.ErrWrongCode)
	}
	other := p
	other.SessionID = s.sessionOf(t, &domain.User{ID: p.UserID, WorkspaceID: p.WorkspaceID}, time.Now())
	_, err = s.ConfirmSecondFactor(ctx, other, code(t, setup.Key, 0))
	wantErr(t, "another session", err, domain.ErrSecondFactorSetupExpired)
	s.wantMail(t)

	recovery, err := s.ConfirmSecondFactor(ctx, p, code(t, setup.Key, 0))
	if err != nil || len(recovery) != domain.RecoveryCodeCount {
		t.Fatalf("confirm: %d codes, %v", len(recovery), err)
	}
	s.wantMail(t, domain.SecurityFactorSet)
	if !s.works(p) || s.works(other) {
		t.Fatal("setting it up ends the other sessions and keeps this one")
	}
	state, err := s.SecondFactor(ctx, p)
	if err != nil || !state.Enabled || state.RecoveryCodesLeft != domain.RecoveryCodeCount {
		t.Fatalf("state = %+v, %v", state, err)
	}
	_, err = s.ConfirmSecondFactor(ctx, p, code(t, setup.Key, 1))
	wantErr(t, "a second answer", err, domain.ErrSecondFactorSetupExpired)

	// Replacing needs the password and a code; a session alone is not enough.
	_, err = s.StartSecondFactor(ctx, p, "wrong-password-guess", code(t, setup.Key, 1))
	wantErr(t, "replace, wrong password", err, domain.ErrInvalidCredentials)
	_, err = s.StartSecondFactor(ctx, p, factorPassword, "")
	wantErr(t, "replace, no code", err, domain.ErrSecondFactorRequired)
	_, err = s.StartSecondFactor(ctx, p, factorPassword, code(t, setup.Key, 40))
	wantErr(t, "replace, wrong code", err, domain.ErrWrongCode)
	next, err := s.StartSecondFactor(ctx, p, factorPassword, recovery[0])
	if err != nil {
		t.Fatal(err)
	}
	s.wantMail(t, domain.SecurityRecoveryCodeUsed)
	if _, err := s.ConfirmSecondFactor(ctx, p, code(t, next.Key, 0)); err != nil {
		t.Fatal(err)
	}
	s.wantMail(t, domain.SecurityFactorReplaced)
	wantErr(t, "old recovery code", s.RemoveSecondFactor(ctx, p, factorPassword, recovery[1]), domain.ErrWrongCode)
	wantErr(t, "old key", s.RemoveSecondFactor(ctx, p, factorPassword, code(t, setup.Key, 1)), domain.ErrWrongCode)
}

func testSecondFactorServiceRemoval(t *testing.T, f *fixture) {
	ctx := context.Background()
	s := newFactorService(t, f)
	ada, grace := s.person(t, "ada", domain.RoleOwner), s.person(t, "grace", domain.RoleOwner)
	key, recovery := s.setUp(t, ada)
	s.setUp(t, grace)
	s.mail.events()

	wantErr(t, "no code", s.RemoveSecondFactor(ctx, ada, factorPassword, ""), domain.ErrSecondFactorRequired)
	wantErr(t, "wrong password", s.RemoveSecondFactor(ctx, ada, "wrong-password-guess", recovery[0]), domain.ErrInvalidCredentials)
	// The owner's route is no way around the own password and code.
	wantErr(t, "own one as a member", s.RemoveMemberSecondFactor(ctx, ada, ada.UserID), domain.ErrInvalidInput)
	reader := s.person(t, "reader", domain.RoleReader)
	wantErr(t, "a reader", s.RemoveMemberSecondFactor(ctx, reader, grace.UserID), domain.ErrPermissionDenied)
	token := ada
	token.APITokenID = 7
	wantErr(t, "an API token", s.RemoveMemberSecondFactor(ctx, token, grace.UserID), domain.ErrPermissionDenied)
	wantErr(t, "nobody", s.RemoveMemberSecondFactor(ctx, ada, 987654), domain.ErrUserNotFound)
	wantErr(t, "without one", s.RemoveMemberSecondFactor(ctx, ada, reader.UserID), domain.ErrNoSecondFactor)
	elsewhere := ada
	elsewhere.WorkspaceID = 99
	wantErr(t, "another workspace", s.RemoveMemberSecondFactor(ctx, elsewhere, grace.UserID), domain.ErrUserNotFound)
	s.wantMail(t)

	// Only a fresh code of the app takes somebody's second factor away.
	wantErr(t, "no fresh code", s.RemoveMemberSecondFactor(ctx, ada, grace.UserID), domain.ErrFreshCodeRequired)
	wantErr(t, "a recovery code", s.RemoveMemberSecondFactor(domain.WithFreshCode(ctx, recovery[1]), ada, grace.UserID), domain.ErrRecoveryCodeNotFresh)
	if !s.works(grace) {
		t.Fatal("a refused removal ended the member's sessions")
	}
	s.wantMail(t)
	if err := s.RemoveMemberSecondFactor(domain.WithFreshCode(ctx, code(t, key, 1)), ada, grace.UserID); err != nil {
		t.Fatal(err)
	}
	if s.works(grace) || !s.works(ada) {
		t.Fatal("the member's sessions end, the owner's do not")
	}
	if notice := s.mail.sent[0]; notice.By != "ada" || notice.Username != "grace" || !strings.HasPrefix(s.mail.to[0], "grace") {
		t.Fatalf("mail to %v: %+v", s.mail.to, notice)
	}
	s.wantMail(t, domain.SecurityFactorRemovedOwner)

	// A mail that fails does not undo what was done.
	s.mail.fail = errors.New("mail server is down")
	if err := s.RemoveSecondFactor(ctx, ada, factorPassword, recovery[0]); err != nil {
		t.Fatal(err)
	}
	s.wantMail(t, domain.SecurityRecoveryCodeUsed, domain.SecurityFactorRemoved)
	if state, err := s.SecondFactor(ctx, ada); err != nil || state.Enabled {
		t.Fatalf("after removal: %+v, %v", state, err)
	}
}

// Whoever has the password and a session cannot try codes for ever.
func testSecondFactorServiceWrongCodes(t *testing.T, f *fixture) {
	ctx := context.Background()
	s := newFactorService(t, f)
	p := s.person(t, "ada", domain.RoleOwner)
	key, recovery := s.setUp(t, p)
	s.mail.events()
	for i := range domain.MaxWrongCodes {
		// The login throttle counts them too; it is not what is tested here.
		if err := s.stores.LoginThrottle.ResetLoginFailures(ctx, fmt.Sprintf("user:%d", p.UserID), ""); err != nil {
			t.Fatal(err)
		}
		wantErr(t, fmt.Sprintf("wrong code %d", i+1), s.RemoveSecondFactor(ctx, p, factorPassword, code(t, key, 40)), domain.ErrWrongCode)
	}
	s.wantMail(t, domain.SecurityCodesStopped)
	if err := s.stores.LoginThrottle.ResetLoginFailures(ctx, fmt.Sprintf("user:%d", p.UserID), ""); err != nil {
		t.Fatal(err)
	}
	wantErr(t, "a right code after the stop", s.RemoveSecondFactor(ctx, p, factorPassword, code(t, key, 1)), domain.ErrCodesStopped)
	if err := s.RemoveSecondFactor(ctx, p, factorPassword, recovery[0]); err != nil {
		t.Fatalf("a recovery code after the stop: %v", err)
	}
}
