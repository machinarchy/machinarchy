package store_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// testSecondFactorSignIn covers the code at sign-in (ADR-123 §1, §4): who is
// asked, that a wrong password says nothing, and that wrong codes are limited
// over all networks and replicas while recovery codes keep working.
func testSecondFactorSignIn(t *testing.T, f *fixture) {
	ctx := context.Background()
	// Two services over one database are two replicas.
	s, replica := newFactorService(t, f), newFactorService(t, f)
	networks := 0
	login := func(s *factorService, name, password, code string) error {
		networks++ // one network each, so only the limits of the account count
		_, err := s.Login(ctx, domain.AuthLoginRequest{Username: name, Password: password, Code: code,
			Client: domain.ClientInfo{IP: fmt.Sprintf("198.51.%d.%d", networks/250, networks%250+1)}})
		return err
	}
	owner, operator := s.person(t, "ada", domain.RoleOwner), s.person(t, "grace", domain.RoleOperator)
	s.person(t, "plain", domain.RoleOwner)

	// Without one nothing changes, also when a code is sent.
	for _, code := range []string{"", "123456"} {
		if err := login(s, "plain", factorPassword, code); err != nil {
			t.Fatalf("an owner without a second factor, code %q: %v", code, err)
		}
	}
	key, recovery := s.setUp(t, owner)
	used := s.setupCode
	s.setUp(t, operator)
	s.mail.events()
	if err := login(s, "grace", factorPassword, ""); err != nil {
		t.Fatalf("an operator who set one up in advance: %v", err)
	}

	// A wrong password gets the answer of an account without one, with any code.
	for _, given := range []string{"", code(t, key, 1), recovery[0]} {
		wantErr(t, "wrong password", login(s, "ada", "wrong-password-guess", given), domain.ErrInvalidCredentials)
	}
	wantErr(t, "nobody", login(s, "nobody", factorPassword, code(t, key, 1)), domain.ErrInvalidCredentials)
	s.wantMail(t)

	wantErr(t, "no code", login(s, "ada", factorPassword, ""), domain.ErrSecondFactorRequired)
	wantErr(t, "nonsense", login(s, "ada", factorPassword, "not-a-code"), domain.ErrWrongCode)
	wantErr(t, "the code of the setup", login(s, "ada", factorPassword, used), domain.ErrWrongCode)

	// The same right code on both replicas at once signs in once.
	next := code(t, key, 1)
	var wg sync.WaitGroup
	results := make([]error, 6)
	for i := range results {
		wg.Go(func() {
			_, results[i] = []*factorService{s, replica}[i%2].Login(ctx, domain.AuthLoginRequest{Username: "ada", Password: factorPassword, Code: next,
				Client: domain.ClientInfo{IP: fmt.Sprintf("203.0.113.%d", i+1)}})
		})
	}
	wg.Wait()
	signedIn := 0
	for _, err := range results {
		if err == nil {
			signedIn++
		} else if !errors.Is(err, domain.ErrWrongCode) {
			t.Fatal(err)
		}
	}
	if signedIn != 1 {
		t.Fatalf("one code signed in %d times", signedIn)
	}
	if err := login(replica, "ada", factorPassword, recovery[0]); err != nil {
		t.Fatalf("a recovery code: %v", err)
	}
	wantErr(t, "a recovery code again", login(s, "ada", factorPassword, recovery[0]), domain.ErrWrongCode)

	// Six wrong ones are counted: the setup's code and five of those at once.
	// The rest up to ten come over many networks and both replicas.
	s.mail.events()
	replica.mail.events()
	for i := range domain.MaxWrongCodes - 6 {
		wantErr(t, "wrong code", login([]*factorService{s, replica}[i%2], "ada", factorPassword, code(t, key, 40)), domain.ErrWrongCode)
	}
	if got := append(s.mail.events(), replica.mail.events()...); len(got) != 1 || got[0] != domain.SecurityCodesStopped {
		t.Fatalf("mails at the stop: %v", got)
	}
	for _, replica := range []*factorService{s, replica} {
		wantErr(t, "after the stop", login(replica, "ada", factorPassword, code(t, key, 1)), domain.ErrCodesStopped)
	}
	wantErr(t, "a wrong password after the stop", login(s, "ada", "wrong-password-guess", code(t, key, 1)), domain.ErrInvalidCredentials)
	if err := login(s, "ada", factorPassword, recovery[1]); err != nil {
		t.Fatalf("a recovery code after the stop: %v", err)
	}
	if err := login(s, "plain", factorPassword, ""); err != nil {
		t.Fatalf("another account after the stop: %v", err)
	}
}

// Wrong codes count as failed sign-ins of the network too, and a right password
// without a code does not forget them.
func testSecondFactorSignInThrottle(t *testing.T, f *fixture) {
	ctx := context.Background()
	s := newFactorService(t, f)
	owner := s.person(t, "ada", domain.RoleOwner)
	key, _ := s.setUp(t, owner)
	login := func(given string) error {
		_, err := s.Login(ctx, domain.AuthLoginRequest{Username: "ada", Password: factorPassword, Code: given, Client: domain.ClientInfo{IP: "192.0.2.7"}})
		return err
	}
	for i := range 3 {
		wantErr(t, fmt.Sprintf("wrong code %d", i+1), login(code(t, key, 40)), domain.ErrWrongCode)
		wantErr(t, "no code", login(""), domain.ErrSecondFactorRequired)
	}
	policy := domain.DefaultLoginThrottlePolicy()
	failure := domain.LoginFailure{Account: fmt.Sprintf("user:%d", owner.UserID), Network: domain.ClientKey("192.0.2.7")}
	if n, err := s.stores.LoginThrottle.RecordLoginFailure(ctx, failure, policy, time.Now()); err != nil || n != 4 {
		t.Fatalf("failures counted = %d, %v, want the three wrong codes and this one", n, err)
	}
	for range policy.FreeFailures {
		if _, err := s.stores.LoginThrottle.RecordLoginFailure(ctx, failure, policy, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	wantErr(t, "a right code while the network waits", login(code(t, key, 1)), domain.ErrLoginThrottled)
}
