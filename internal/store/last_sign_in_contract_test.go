package store_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// testLastSignIn: a sign-in returns the one before it and counts the failed
// tries since then (135.3). It stays when the ended session is deleted.
func testLastSignIn(t *testing.T, f *fixture) {
	ctx := context.Background()
	alice := f.member(t, "alice", domain.RoleOwner)
	bob := f.member(t, "bob", domain.RoleReader)
	policy := domain.LoginThrottlePolicy{FreeFailures: 100, BaseDelay: time.Second, MaxDelay: time.Second, IPMaxFailures: 100, AccountMaxFailures: 100, Window: time.Minute}
	now := time.Now().UTC().Truncate(time.Second)
	signIn := func(user *domain.User, at time.Time, agent, ip string) *domain.PreviousSignIn {
		t.Helper()
		id, err := domain.NewSessionID()
		if err != nil {
			t.Fatal(err)
		}
		previous, err := f.stores.Sessions.CreateSession(ctx, domain.Session{ID: id, UserID: user.ID, WorkspaceID: user.WorkspaceID,
			CreatedAt: at, ExpiresAt: at.Add(time.Hour), UserAgent: agent, ClientIP: ip})
		if err != nil {
			t.Fatal(err)
		}
		return previous
	}
	fail := func(user *domain.User, at time.Time, signIn bool) {
		t.Helper()
		if _, err := f.stores.LoginThrottle.RecordLoginFailure(ctx, domain.LoginFailure{Account: fmt.Sprintf("user:%d", user.ID), Network: "192.0.2.9",
			UserID: user.ID, WorkspaceID: user.WorkspaceID, SignIn: signIn}, policy, at); err != nil {
			t.Error(err)
		}
	}

	// Nothing is known before the first sign-in, also not what failed before it.
	fail(alice, now, true)
	if got := signIn(alice, now, "machinarchy-cli/1 (linux/amd64)", "203.0.113.7"); got != nil {
		t.Fatalf("the first sign-in returned %+v", got)
	}
	// Tries at once are all counted, more than a throttle window apart too;
	// those of somebody else, and a wrong password of one who is signed in, not.
	var tries sync.WaitGroup
	for range 5 {
		tries.Go(func() { fail(alice, now.Add(time.Second), true) })
	}
	tries.Wait()
	fail(alice, now.Add(time.Hour), true)
	fail(alice, now.Add(time.Hour), false)
	fail(bob, now, true)

	later := now.Add(30 * 24 * time.Hour)
	pruner, ok := f.stores.Sessions.(domain.SessionPruner)
	if !ok {
		t.Fatal("the session store prunes nothing")
	}
	if n, err := pruner.PruneSessions(ctx, later, 100); err != nil || n != 1 {
		t.Fatalf("%d sessions pruned, %v; want the one of the first sign-in", n, err)
	}
	want := domain.PreviousSignIn{At: now, Client: "CLI on Linux", ClientIP: "203.0.113.7", FailedTries: 6}
	if got := signIn(alice, later, "\x1b[31m"+string([]byte{0xff}), "203.0.113.8"); got == nil || *got != want {
		t.Fatalf("the second sign-in returned %+v, want %+v", got, want)
	}
	// The count starts again, and each account has its own.
	want = domain.PreviousSignIn{At: later, Client: "Another program", ClientIP: "203.0.113.8"}
	if got := signIn(alice, later.Add(time.Minute), "", ""); got == nil || *got != want {
		t.Fatalf("the third sign-in returned %+v, want %+v", got, want)
	}
	if got := signIn(bob, now, "", ""); got != nil {
		t.Fatalf("bob's first sign-in returned %+v", got)
	}
}
