package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/platform/sessionkey"
	"github.com/machinarchy/machinarchy/internal/service"
)

// testLoginThrottleAtOnce covers sign-ins sent at the same moment (128.8): they
// are counted before the password is checked, on both engines.
func testLoginThrottleAtOnce(t *testing.T, f *fixture) {
	ctx := context.Background()
	const password = "correct-horse-battery"
	// The bursts use a slower hash than the default, so that every attempt
	// arrives while the first ones are still being checked.
	hashAt := func(cost int) string {
		t.Helper()
		hash, err := bcrypt.GenerateFromPassword([]byte(password), cost)
		if err != nil {
			t.Fatal(err)
		}
		return string(hash)
	}
	slow, fast := hashAt(12), hashAt(bcrypt.MinCost)
	keys, err := sessionkey.New(strings.Repeat("k", 32), nil)
	if err != nil {
		t.Fatal(err)
	}
	account := func(name, hash string) *domain.User {
		t.Helper()
		user, err := f.stores.Users.CreateUser(ctx, name, name+"@example.test", hash)
		if err != nil {
			t.Fatal(err)
		}
		return user
	}
	auth := func(policy domain.LoginThrottlePolicy) domain.AuthService {
		t.Helper()
		s, err := service.NewAuthService(f.stores.Users, f.stores.Sessions, keys, 0, service.WithLoginThrottle(f.stores.LoginThrottle, policy))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	login := func(ctx context.Context, s domain.AuthService, name, password, ip string) error {
		_, err := s.Login(ctx, domain.AuthLoginRequest{Username: name, Password: password, Client: domain.ClientInfo{IP: ip}})
		return err
	}
	// checked sends 30 wrong passwords at once and counts those that were
	// compared with the account's hash.
	checked := func(s domain.AuthService, name string, ip func(int) string) int {
		t.Helper()
		var mu sync.Mutex
		var wg sync.WaitGroup
		start := make(chan struct{})
		compared := 0
		for i := range 30 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				err := login(ctx, s, name, "wrong-password-guess", ip(i))
				switch {
				case errors.Is(err, domain.ErrInvalidCredentials):
					mu.Lock()
					compared++
					mu.Unlock()
				case !errors.Is(err, domain.ErrLoginThrottled):
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		return compared
	}

	policy := domain.DefaultLoginThrottlePolicy()
	account("burst", slow)
	if n := checked(auth(policy), "burst", func(int) string { return "192.0.2.10" }); n < 1 || n > policy.FreeFailures {
		t.Fatalf("one network, 30 at once: %d passwords checked, want at most %d", n, policy.FreeFailures)
	}

	// Over many networks the account's own limit holds too.
	spread := policy
	spread.AccountMaxFailures = 8
	account("spread", slow)
	if n := checked(auth(spread), "spread", func(i int) string { return fmt.Sprintf("198.51.100.%d", i) }); n < 1 || n > spread.AccountMaxFailures {
		t.Fatalf("30 networks at once: %d passwords checked, want at most %d", n, spread.AccountMaxFailures)
	}

	// A right password costs no failure: not on the account, and not on the
	// network, also when it is one failure short of its limit.
	tight := policy
	tight.IPMaxFailures = 3
	s := auth(tight)
	owner := account("owner", fast)
	const ip = "203.0.113.20"
	for _, name := range []string{"nobody-1", "nobody-2"} {
		if err := login(ctx, s, name, "wrong-password-guess", ip); !errors.Is(err, domain.ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	for i := range tight.FreeFailures + 2 {
		if err := login(ctx, s, "owner", password, ip); err != nil {
			t.Fatalf("right password %d: %v", i+1, err)
		}
	}
	count, err := f.stores.LoginThrottle.RecordLoginFailure(ctx, domain.LoginFailure{Account: fmt.Sprintf("user:%d", owner.ID)}, tight, time.Now())
	if err != nil || count != 1 {
		t.Fatalf("failures on the account after right passwords = %d, %v; want only this one", count, err)
	}

	// A client that hangs up during the check is counted all the same.
	gone := account("gone", fast)
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	wrapped := &cancelAfterAdmit{LoginThrottleStore: f.stores.LoginThrottle, cancel: cancel}
	hangUp, err := service.NewAuthService(f.stores.Users, f.stores.Sessions, keys, 0, service.WithLoginThrottle(wrapped, policy))
	if err != nil {
		t.Fatal(err)
	}
	_ = login(cancelled, hangUp, "gone", "wrong-password-guess", "203.0.113.30")
	count, err = f.stores.LoginThrottle.RecordLoginFailure(ctx, domain.LoginFailure{Account: fmt.Sprintf("user:%d", gone.ID)}, policy, time.Now())
	if err != nil || count != 2 {
		t.Fatalf("failures after a hung-up guess and one more = %d, %v; want 2", count, err)
	}
}

// cancelAfterAdmit cancels the caller's context once the attempt is let
// through, as a client that hangs up does.
type cancelAfterAdmit struct {
	domain.LoginThrottleStore
	cancel context.CancelFunc
}

func (c *cancelAfterAdmit) AdmitLogin(ctx context.Context, account, network string, policy domain.LoginThrottlePolicy, now time.Time) (time.Time, error) {
	until, err := c.LoginThrottleStore.AdmitLogin(ctx, account, network, policy, now)
	c.cancel()
	return until, err
}

// testLoginThrottleStaleAttempt: an attempt that was never released, because
// its process died, stops counting although other sign-ins go on (128.19).
func testLoginThrottleStaleAttempt(t *testing.T, f *fixture) {
	ctx := context.Background()
	store := f.stores.LoginThrottle
	policy := domain.DefaultLoginThrottlePolicy()
	const account, network = "name:stale", "192.0.2.77"
	// Attempts at once: admitted and not yet released.
	admit := func(at time.Time) bool {
		t.Helper()
		until, err := store.AdmitLogin(ctx, account, network, policy, at)
		if err != nil {
			t.Fatal(err)
		}
		return until.IsZero()
	}
	release := func(admittedAt time.Time) {
		t.Helper()
		if err := store.ReleaseLogin(ctx, account, network, admittedAt); err != nil {
			t.Fatal(err)
		}
	}
	// room counts the attempts let through at once, and releases them.
	room := func(at time.Time) int {
		t.Helper()
		n := 0
		for n < 2*policy.FreeFailures && admit(at) {
			n++
		}
		for range n {
			release(at)
		}
		return n
	}

	start := time.Now()
	if !admit(start) { // never released
		t.Fatal("the first attempt was refused")
	}
	// It counts while it may still be checked, also after other sign-ins.
	if n := room(start.Add(20 * time.Second)); n != policy.FreeFailures-1 {
		t.Fatalf("room beside a pending attempt = %d, want %d", n, policy.FreeFailures-1)
	}
	for seconds := 25; seconds <= 90; seconds += 5 {
		at := start.Add(time.Duration(seconds) * time.Second)
		if !admit(at) {
			t.Fatalf("a sign-in at %d s was refused", seconds)
		}
		release(at)
	}
	if n := room(start.Add(91 * time.Second)); n != policy.FreeFailures {
		t.Fatalf("room after the lease of the lost attempt = %d, want %d", n, policy.FreeFailures)
	}

	// Attempts held over the turn of a generation are still bounded.
	later := start.Add(time.Hour)
	for i := range policy.FreeFailures {
		if !admit(later) {
			t.Fatalf("attempt %d was refused", i+1)
		}
	}
	if admit(later.Add(31 * time.Second)) {
		t.Fatal("one more than the limit was let through while the others are pending")
	}

	// An attempt that ends after the turn does not take a newer one with it.
	later = later.Add(time.Hour)
	at := func(d time.Duration) time.Time { return later.Add(d) }
	if !admit(at(0)) || !admit(at(31*time.Second)) {
		t.Fatal("the attempts around the turn were refused")
	}
	for range policy.FreeFailures - 2 {
		if !admit(at(59 * time.Second)) {
			t.Fatal("an attempt under the limit was refused")
		}
	}
	release(at(0))
	if !admit(at(59500 * time.Millisecond)) {
		t.Fatal("the place of the released attempt was not free")
	}
	if admit(at(60 * time.Second)) {
		t.Fatal("a release after the turn freed a second place")
	}
}
