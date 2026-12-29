package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/machinarchy/machinarchy/internal/domain"
)

const rightPassword = "correct-horse-battery"

func hashAt(t *testing.T, cost int) string {
	t.Helper()
	hash, err := bcrypt.GenerateFromPassword([]byte(rightPassword), cost)
	if err != nil {
		t.Fatal(err)
	}
	return string(hash)
}

// UseCheapPasswordHashesInTests is for other packages: this one tests the cost
// a server really uses.
func TestPasswordCostIsTheOneOfAServer(t *testing.T) {
	if passwordCost != 12 {
		t.Fatalf("password cost = %d, want 12", passwordCost)
	}
}

// Every refusal costs the work of one comparison at the current cost, so the
// time says neither whether an account exists nor how old its hash is (145.18).
func TestARefusedPasswordCostsTheSameWork(t *testing.T) {
	t.Parallel()
	checker, err := newPasswordChecker(passwordCost)
	if err != nil {
		t.Fatal(err)
	}
	work := 0
	checker.compare = func(hash, _ []byte) bool {
		cost, err := bcrypt.Cost(hash)
		if err != nil {
			t.Fatalf("compared with %q, which costs nothing: %v", hash, err)
		}
		work += 1 << cost
		return false
	}
	hashes := map[string]string{"no account": "", "locked account": domain.LockedPasswordHash, "new hash": string(checker.dummies[passwordCost])}
	for cost := bcrypt.MinCost; cost < passwordCost; cost++ {
		hashes[fmt.Sprint("hash of cost ", cost)] = string(checker.dummies[cost])
	}
	for name, hash := range hashes {
		work = 0
		if ok, renew := checker.matches(hash, "not-the-password"); ok || renew || work != 1<<passwordCost {
			t.Errorf("%s: matches = %v, %v with the work of %d, want a refusal with %d", name, ok, renew, work, 1<<passwordCost)
		}
	}
}

// The real comparison takes a dummy for a hash: a malformed one would be
// refused at once and cost nothing.
func TestDummyHashesAreRealHashes(t *testing.T) {
	t.Parallel()
	for _, cost := range []int{bcrypt.MinCost, bcrypt.MinCost + 1} {
		dummy, err := dummyHash(cost)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := bcrypt.Cost(dummy); err != nil || got != cost {
			t.Errorf("cost of %q = %d, %v; want %d", dummy, got, err, cost)
		}
		if err := bcrypt.CompareHashAndPassword(dummy, []byte("x")); !errors.Is(err, bcrypt.ErrMismatchedHashAndPassword) {
			t.Errorf("comparison with a dummy = %v, want a mismatch", err)
		}
	}
}

func TestSignInRenewsAnOldHash(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	login := func(auth *authService, password string) error {
		_, err := auth.Login(ctx, domain.AuthLoginRequest{Username: "alice", Password: password})
		return err
	}
	setup := func(t *testing.T, cost int) (*memUsers, *authService, string) {
		old := hashAt(t, cost)
		users := &memUsers{}
		if _, err := users.CreateUser(ctx, "alice", "", old); err != nil {
			t.Fatal(err)
		}
		auth, _ := newTestAuth(t, users, time.Hour)
		return users, auth, old
	}

	t.Run("right password", func(t *testing.T) {
		users, auth, old := setup(t, bcrypt.DefaultCost)
		if err := login(auth, "not-the-password"); !errors.Is(err, domain.ErrInvalidCredentials) || users.users[0].PasswordHash != old {
			t.Fatalf("a wrong password = %v, hash changed: %v", err, users.users[0].PasswordHash != old)
		}
		if err := login(auth, rightPassword); err != nil {
			t.Fatalf("an old password no longer works: %v", err)
		}
		renewed := users.users[0].PasswordHash
		if cost, err := bcrypt.Cost([]byte(renewed)); err != nil || cost != passwordCost {
			t.Fatalf("hash after the sign-in has cost %d, %v; want %d", cost, err, passwordCost)
		}
		if err := login(auth, rightPassword); err != nil || users.users[0].PasswordHash != renewed {
			t.Fatalf("second sign-in = %v, hash written again: %v", err, users.users[0].PasswordHash != renewed)
		}
	})
	t.Run("the store fails", func(t *testing.T) {
		users, auth, old := setup(t, bcrypt.MinCost)
		var logs strings.Builder
		auth.logger = slog.New(slog.NewTextHandler(&logs, nil))
		users.renewFailed = errors.New("database is down")
		if err := login(auth, rightPassword); err != nil {
			t.Fatalf("a hash that could not be renewed stopped the sign-in: %v", err)
		}
		if !strings.Contains(logs.String(), "not renewed") || strings.Contains(logs.String(), rightPassword) || strings.Contains(logs.String(), old) {
			t.Fatalf("log: %s", logs.String())
		}
	})
	t.Run("a dearer hash stays", func(t *testing.T) {
		users, auth, old := setup(t, passwordCost+1)
		if err := login(auth, rightPassword); err != nil || users.users[0].PasswordHash != old {
			t.Fatalf("sign-in = %v, hash changed: %v", err, users.users[0].PasswordHash != old)
		}
	})
}
