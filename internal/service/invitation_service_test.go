package service

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

type invFakeStore struct {
	added                  []domain.NewMember
	reissued               []string
	reissueErr, addErr     error
	created                []domain.NewInvitation
	revoked                []int
	acceptErr, checkErr    error
	acceptHash, acceptUser string
}

func (f *invFakeStore) CreateInvitation(_ context.Context, n domain.NewInvitation) (*domain.Invitation, error) {
	f.created = append(f.created, n)
	return &domain.Invitation{ID: len(f.created), Email: n.Email, Role: n.Role, ExpiresAt: n.ExpiresAt}, nil
}
func (f *invFakeStore) AddMember(_ context.Context, m domain.NewMember) (*domain.User, error) {
	f.added = append(f.added, m)
	if f.addErr != nil {
		return nil, f.addErr
	}
	return &domain.User{ID: 11, Username: m.Username, Role: m.Role}, nil
}
func (f *invFakeStore) ReissueMemberLink(_ context.Context, _ domain.WorkspaceID, _, _ int, hash string, _ time.Time) error {
	f.reissued = append(f.reissued, hash)
	return f.reissueErr
}
func (f *invFakeStore) ListInvitations(context.Context, domain.WorkspaceID) ([]domain.Invitation, error) {
	return nil, nil
}
func (f *invFakeStore) RevokeInvitation(_ context.Context, _ domain.WorkspaceID, id int) error {
	f.revoked = append(f.revoked, id)
	return nil
}
func (f *invFakeStore) CheckInvitation(context.Context, string, time.Time) error { return f.checkErr }
func (f *invFakeStore) AcceptInvitation(_ context.Context, hash, username, _ string, _ time.Time) (*domain.User, error) {
	f.acceptHash, f.acceptUser = hash, username
	if f.acceptErr != nil {
		return nil, f.acceptErr
	}
	return &domain.User{ID: 9, Username: username, Role: domain.RoleReader}, nil
}

type invFakeUsers struct {
	domain.UserStore
	existing string
}

func (f *invFakeUsers) GetUserByEmail(_ context.Context, email string) (*domain.User, error) {
	if email == f.existing {
		return &domain.User{ID: 5, Email: email}, nil
	}
	return nil, sql.ErrNoRows
}

type invFakeMailer struct {
	sent []domain.InvitationMail
	to   []string
	err  error
}

func (f *invFakeMailer) SendInvitation(_ context.Context, to string, m domain.InvitationMail) error {
	f.to, f.sent = append(f.to, to), append(f.sent, m)
	return f.err
}

var invOwner = domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, Username: "alice"}

func newInvSvc(t *testing.T, store *invFakeStore, users *invFakeUsers, mailer domain.Mailer) domain.InvitationService {
	t.Helper()
	svc, err := NewInvitationService(store, users, mailer, "https://m.example.test")
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestInviteSendsTokenAndStoresOnlyItsHash(t *testing.T) {
	t.Parallel()
	store, mailer := &invFakeStore{}, &invFakeMailer{}
	svc := newInvSvc(t, store, &invFakeUsers{}, mailer)

	got, err := svc.Invite(context.Background(), invOwner, domain.InvitationRequest{Email: " New@Example.test ", Role: domain.RoleOperator})
	if err != nil || got.Email != "new@example.test" || got.ID != 0 {
		t.Fatalf("invite = %+v, %v", got, err)
	}
	if len(mailer.sent) != 1 || len(store.created) != 1 || mailer.to[0] != "new@example.test" {
		t.Fatalf("sent=%v created=%v", mailer.to, store.created)
	}
	token := mailer.sent[0].Token
	if len(token) < 43 || store.created[0].TokenHash == token || store.created[0].TokenHash != HashInvitationToken(token) {
		t.Fatalf("token %q must be long and stored only as its hash %q", token, store.created[0].TokenHash)
	}
	if ttl := time.Until(store.created[0].ExpiresAt); ttl < 7*time.Hour || ttl > 8*time.Hour {
		t.Errorf("expiry in %v, want about 8 hours", ttl)
	}
	// Tokens differ per invitation.
	_, _ = svc.Invite(context.Background(), invOwner, domain.InvitationRequest{Email: "b@example.test", Role: domain.RoleReader})
	if mailer.sent[1].Token == token {
		t.Error("two invitations got the same token")
	}
}

func TestInviteRefusals(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		principal domain.Principal
		request   domain.InvitationRequest
		noMailer  bool
		want      error
	}{
		{"owner role", invOwner, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleOwner}, false, domain.ErrInvalidInput},
		{"unknown role", invOwner, domain.InvitationRequest{Email: "a@example.test", Role: "root"}, false, domain.ErrInvalidInput},
		{"empty email", invOwner, domain.InvitationRequest{Email: " ", Role: domain.RoleReader}, false, domain.ErrInvalidInput},
		{"display name form", invOwner, domain.InvitationRequest{Email: "Bob <b@example.test>", Role: domain.RoleReader}, false, domain.ErrInvalidInput},
		{"header injection", invOwner, domain.InvitationRequest{Email: "a@example.test\r\nBcc: x@example.test", Role: domain.RoleReader}, false, domain.ErrInvalidInput},
		{"operator principal", domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator}, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleReader}, false, domain.ErrPermissionDenied},
		{"api token principal", domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 3}, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleReader}, false, domain.ErrPermissionDenied},
		{"no mail configured", invOwner, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleReader}, true, domain.ErrMailNotConfigured},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			store, mailer := &invFakeStore{}, &invFakeMailer{}
			var m domain.Mailer = mailer
			if c.noMailer {
				m = nil
			}
			svc := newInvSvc(t, store, &invFakeUsers{}, m)
			if _, err := svc.Invite(context.Background(), c.principal, c.request); !errors.Is(err, c.want) {
				t.Fatalf("error = %v, want %v", err, c.want)
			}
			if len(store.created) != 0 || len(mailer.sent) != 0 {
				t.Errorf("a refused invitation stored %d and sent %d", len(store.created), len(mailer.sent))
			}
		})
	}
}

func TestInviteExistingAccountLooksTheSameAndSendsNothing(t *testing.T) {
	t.Parallel()
	store, mailer := &invFakeStore{}, &invFakeMailer{}
	svc := newInvSvc(t, store, &invFakeUsers{existing: "taken@example.test"}, mailer)
	got, err := svc.Invite(context.Background(), invOwner, domain.InvitationRequest{Email: "Taken@example.test", Role: domain.RoleReader})
	if err != nil || got.Email != "taken@example.test" || got.Role != domain.RoleReader || got.ExpiresAt.IsZero() {
		t.Fatalf("invite = %+v, %v", got, err)
	}
	if len(store.created) != 0 || len(mailer.sent) != 0 {
		t.Fatalf("an existing account got an invitation: created=%d sent=%d", len(store.created), len(mailer.sent))
	}
}

func TestInviteRevokesWhenDeliveryFails(t *testing.T) {
	t.Parallel()
	store := &invFakeStore{}
	svc := newInvSvc(t, store, &invFakeUsers{}, &invFakeMailer{err: errors.New("smtp: dial tcp secret-host:25: refused")})
	_, err := svc.Invite(context.Background(), invOwner, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleReader})
	if !errors.Is(err, domain.ErrMailFailed) || strings.Contains(err.Error(), "secret-host") {
		t.Fatalf("error = %v, want a generic ErrMailFailed", err)
	}
	if len(store.revoked) != 1 {
		t.Fatalf("an undelivered invitation must be revoked, revoked = %v", store.revoked)
	}
}

// A mail that may have arrived holds a token that must keep working.
func TestInviteStaysWhenTheMailMayHaveBeenSent(t *testing.T) {
	t.Parallel()
	store := &invFakeStore{}
	svc := newInvSvc(t, store, &invFakeUsers{}, &invFakeMailer{err: fmt.Errorf("%w: read tcp secret-host:25: EOF", domain.ErrMailUnconfirmed)})
	_, err := svc.Invite(context.Background(), invOwner, domain.InvitationRequest{Email: "a@example.test", Role: domain.RoleReader})
	if !errors.Is(err, domain.ErrMailUnconfirmed) || strings.Contains(err.Error(), "secret-host") {
		t.Fatalf("error = %v, want a generic ErrMailUnconfirmed", err)
	}
	if len(store.created) != 1 || len(store.revoked) != 0 {
		t.Fatalf("created %d, revoked %v; want one invitation that stays", len(store.created), store.revoked)
	}
}

func TestAcceptValidatesAndHashesTheToken(t *testing.T) {
	t.Parallel()
	store := &invFakeStore{}
	svc := newInvSvc(t, store, &invFakeUsers{}, nil)
	user, err := svc.Accept(context.Background(), "192.0.2.1", "the-token", " Newbie ", "correct horse battery")
	if err != nil || user.Username != "newbie" || store.acceptHash != HashInvitationToken("the-token") || store.acceptHash == "the-token" {
		t.Fatalf("accept = %+v, %v, hash %q", user, err, store.acceptHash)
	}
	for name, args := range map[string][3]string{
		"short password":  {"t", "newbie", "short"},
		"long password":   {"t", "newbie", strings.Repeat("x", 73)},
		"empty username":  {"t", " ", "correct horse battery"},
		"username spaces": {"t", "new bie", "correct horse battery"},
		"username at":     {"t", "a@b", "correct horse battery"},
		"common password": {"t", "newbie", "123qweasdzxc"},
		"has username":    {"t", "newbie", "my newbie phrase"},
	} {
		if _, err := svc.Accept(context.Background(), "192.0.2.1", args[0], args[1], args[2]); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: error = %v, want ErrInvalidInput", name, err)
		}
	}
	for name, token := range map[string]string{"empty": "", "huge": strings.Repeat("x", 300)} {
		if _, err := svc.Accept(context.Background(), "192.0.2.1", token, "newbie", "correct horse battery"); !errors.Is(err, domain.ErrInvitationInvalid) {
			t.Errorf("%s token: error = %v, want ErrInvitationInvalid", name, err)
		}
	}
	store.acceptErr = domain.ErrInvitationInvalid
	if _, err := svc.Accept(context.Background(), "192.0.2.1", "x", "newbie", "correct horse battery"); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Errorf("store error not passed on: %v", err)
	}
}

// H3 (144.2): a token that is not valid costs no password hash and does not
// reach the transaction; a valid one is hashed once.
func TestAcceptChecksTheTokenBeforeHashing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		checkErr error
		hashes   int
	}{
		"unknown, used or expired": {domain.ErrInvitationInvalid, 0},
		"store failure":            {errors.New("database is down"), 0},
		"valid":                    {nil, 1},
	} {
		store := &invFakeStore{checkErr: tc.checkErr}
		svc := newInvSvc(t, store, &invFakeUsers{}, nil)
		hashes := 0
		svc.(*invitationService).hash = func([]byte, int) ([]byte, error) { hashes++; return []byte("hash"), nil }
		_, err := svc.Accept(context.Background(), "192.0.2.1", "token", "newbie", "correct horse battery")
		if !errors.Is(err, tc.checkErr) || hashes != tc.hashes || (store.acceptHash != "") != (tc.checkErr == nil) {
			t.Errorf("%s: err = %v, %d hashes (want %d), accepted hash %q", name, err, hashes, tc.hashes, store.acceptHash)
		}
	}
}

// acceptThrottle records what the service counts.
type acceptThrottle struct {
	domain.LoginThrottleStore
	until             time.Time
	admitted, failed  []string
	released          int
	releasedCancelled bool
}

func (a *acceptThrottle) AdmitLogin(_ context.Context, account, _ string, _ domain.LoginThrottlePolicy, _ time.Time) (time.Time, error) {
	a.admitted = append(a.admitted, account)
	return a.until, nil
}
func (a *acceptThrottle) ReleaseLogin(ctx context.Context, _, _ string, _ time.Time) error {
	a.released++
	a.releasedCancelled = a.releasedCancelled || ctx.Err() != nil
	return nil
}
func (a *acceptThrottle) RecordLoginFailure(ctx context.Context, f domain.LoginFailure, _ domain.LoginThrottlePolicy, _ time.Time) (int, error) {
	if ctx.Err() == nil {
		a.failed = append(a.failed, f.Account)
	}
	return len(a.failed), nil
}

func TestAcceptCountsRefusedTokensPerNetwork(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		checkErr, acceptErr error
		password            string
		counted             int
	}{
		"invalid token": {checkErr: domain.ErrInvitationInvalid, counted: 1},
		"wrong name":    {acceptErr: domain.ErrInvitationInvalid, counted: 1},
		"name taken":    {acceptErr: domain.ErrUserAlreadyExists, counted: 1},
		"weak password": {password: "short"},
		"store failure": {checkErr: errors.New("database is down")},
		"success":       {},
	} {
		throttle := &acceptThrottle{}
		svc, err := NewInvitationService(&invFakeStore{checkErr: tc.checkErr, acceptErr: tc.acceptErr}, &invFakeUsers{}, nil, "",
			WithInvitationThrottle(throttle, domain.DefaultLoginThrottlePolicy()))
		if err != nil {
			t.Fatal(err)
		}
		password := tc.password
		if password == "" {
			password = "correct horse battery"
		}
		// The client has hung up: the attempt is counted and released anyway.
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, _ = svc.Accept(ctx, "2001:db8::7", "token", "newbie", password)
		if len(throttle.failed) != tc.counted || throttle.released != 1 || throttle.releasedCancelled {
			t.Errorf("%s: counted %v (want %d), released %d", name, throttle.failed, tc.counted, throttle.released)
		}
		if throttle.admitted[0] != "invite-from:2001:db8::/64" {
			t.Errorf("%s: counted under %q", name, throttle.admitted[0])
		}
	}

	store := &invFakeStore{}
	svc, err := NewInvitationService(store, &invFakeUsers{}, nil, "",
		WithInvitationThrottle(&acceptThrottle{until: time.Now().Add(time.Hour)}, domain.DefaultLoginThrottlePolicy()))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Accept(context.Background(), "192.0.2.1", "token", "newbie", "correct horse battery"); !errors.Is(err, domain.ErrLoginThrottled) || store.acceptHash != "" {
		t.Errorf("a waiting network: error = %v, accepted %q", err, store.acceptHash)
	}
}

func TestListAndRevokeNeedAHumanOwner(t *testing.T) {
	t.Parallel()
	svc := newInvSvc(t, &invFakeStore{}, &invFakeUsers{}, nil)
	token := domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 2}
	if _, err := svc.List(context.Background(), token); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("list with API token = %v", err)
	}
	if err := svc.Revoke(context.Background(), domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleReader}, 1); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("revoke as reader = %v", err)
	}
	if err := svc.Revoke(context.Background(), invOwner, 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("revoke id 0 = %v", err)
	}
}

func TestAddMemberIssuesAHashedOneTimeToken(t *testing.T) {
	t.Parallel()
	store := &invFakeStore{}
	svc := newInvSvc(t, store, &invFakeUsers{}, nil) // adding needs no mail
	link, err := svc.AddMember(context.Background(), invOwner, " Alice ", " Alice@Example.test ", domain.RoleReader)
	if err != nil || link.Username != "alice" || link.UserID != 11 || len(link.Token) < 43 {
		t.Fatalf("add = %+v, %v", link, err)
	}
	m := store.added[0]
	if m.Username != "alice" || m.Email != "alice@example.test" || m.TokenHash != HashInvitationToken(link.Token) || m.TokenHash == link.Token {
		t.Fatalf("stored member = %+v: only the token's hash may be stored", m)
	}
	if ttl := time.Until(m.ExpiresAt); ttl < 23*time.Hour || ttl > 24*time.Hour {
		t.Errorf("activation expires in %v, want about 24h", ttl)
	}
	if _, err := svc.AddMember(context.Background(), invOwner, "bob", "", domain.RoleOperator); err != nil || store.added[1].Email != "" {
		t.Errorf("an email is optional: %v, %+v", err, store.added[1])
	}
	again, _ := svc.AddMember(context.Background(), invOwner, "carol", "", domain.RoleReader)
	if again.Token == link.Token {
		t.Error("two members got the same token")
	}
}

func TestAddMemberRefusals(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		principal   domain.Principal
		user, email string
		role        domain.Role
		want        error
	}{
		"owner role":      {invOwner, "a", "", domain.RoleOwner, domain.ErrInvalidInput},
		"bad role":        {invOwner, "a", "", "root", domain.ErrInvalidInput},
		"empty name":      {invOwner, " ", "", domain.RoleReader, domain.ErrInvalidInput},
		"name with space": {invOwner, "a b", "", domain.RoleReader, domain.ErrInvalidInput},
		"name with at":    {invOwner, "a@b", "", domain.RoleReader, domain.ErrInvalidInput},
		"long name":       {invOwner, strings.Repeat("x", 65), "", domain.RoleReader, domain.ErrInvalidInput},
		"bad email":       {invOwner, "a", "Bob <b@example.test>", domain.RoleReader, domain.ErrInvalidInput},
		"operator":        {domain.Principal{UserID: 2, WorkspaceID: 1, Role: domain.RoleOperator}, "a", "", domain.RoleReader, domain.ErrPermissionDenied},
		"api token":       {domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 4}, "a", "", domain.RoleReader, domain.ErrPermissionDenied},
	} {
		store := &invFakeStore{}
		svc := newInvSvc(t, store, &invFakeUsers{}, nil)
		if _, err := svc.AddMember(context.Background(), c.principal, c.user, c.email, c.role); !errors.Is(err, c.want) {
			t.Errorf("%s: error = %v, want %v", name, err, c.want)
		}
		if len(store.added) != 0 {
			t.Errorf("%s: a refused add reached the store", name)
		}
	}
	store := &invFakeStore{addErr: domain.ErrUserAlreadyExists}
	if _, err := newInvSvc(t, store, &invFakeUsers{}, nil).AddMember(context.Background(), invOwner, "a", "", domain.RoleReader); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Errorf("a taken username must pass through: %v", err)
	}
}

func TestReissueLink(t *testing.T) {
	t.Parallel()
	store := &invFakeStore{}
	svc := newInvSvc(t, store, &invFakeUsers{}, nil)
	link, err := svc.ReissueLink(context.Background(), invOwner, 11)
	if err != nil || link.UserID != 11 || store.reissued[0] != HashInvitationToken(link.Token) {
		t.Fatalf("reissue = %+v, %v, stored %v", link, err, store.reissued)
	}
	store.reissueErr = domain.ErrMemberActive
	if _, err := svc.ReissueLink(context.Background(), invOwner, 11); !errors.Is(err, domain.ErrMemberActive) {
		t.Errorf("an active account must be refused: %v", err)
	}
	if _, err := svc.ReissueLink(context.Background(), invOwner, 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Errorf("id 0: %v", err)
	}
	if _, err := svc.ReissueLink(context.Background(), domain.Principal{UserID: 1, WorkspaceID: 1, Role: domain.RoleOwner, APITokenID: 2}, 11); !errors.Is(err, domain.ErrPermissionDenied) {
		t.Errorf("an API token must be refused: %v", err)
	}
}
