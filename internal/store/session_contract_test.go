package store_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/machinarchy/machinarchy/internal/domain"
	"github.com/machinarchy/machinarchy/internal/store"
)

// testSessions covers the user_sessions table and the session store (AUDIT S-08)
// on both engines.
func testSessions(t *testing.T, f *fixture) {
	ctx := context.Background()
	alice := f.member(t, "alice", domain.RoleOperator)
	bob := f.member(t, "bob", domain.RoleReader)
	now := time.Now().UTC().Truncate(time.Second)
	newSession := func(user *domain.User, created time.Time, ttl time.Duration) string {
		t.Helper()
		id, err := domain.NewSessionID()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.stores.Sessions.CreateSession(ctx, domain.Session{ID: id, UserID: user.ID, WorkspaceID: user.WorkspaceID,
			CreatedAt: created, ExpiresAt: created.Add(ttl), UserAgent: "ua", ClientIP: "192.0.2.1"}); err != nil {
			t.Fatal(err)
		}
		return id
	}
	a1, a2 := newSession(alice, now, time.Hour), newSession(alice, now.Add(time.Second), time.Hour)
	b1 := newSession(bob, now, time.Hour)

	// The per-request check returns the current role and nothing for others.
	if role, err := f.stores.Sessions.GetSessionRole(ctx, a1, alice.ID, alice.WorkspaceID, now); err != nil || role != domain.RoleOperator {
		t.Fatalf("active session role = %q, %v", role, err)
	}
	for name, check := range map[string]func() error{
		"another user's session": func() error {
			_, err := f.stores.Sessions.GetSessionRole(ctx, b1, alice.ID, alice.WorkspaceID, now)
			return err
		},
		"unknown session": func() error {
			_, err := f.stores.Sessions.GetSessionRole(ctx, "ffffffffffffffffffffffffffffffff", alice.ID, alice.WorkspaceID, now)
			return err
		},
		"after expiry": func() error {
			_, err := f.stores.Sessions.GetSessionRole(ctx, a1, alice.ID, alice.WorkspaceID, now.Add(2*time.Hour))
			return err
		},
		"malformed id": func() error {
			_, err := f.stores.Sessions.GetSessionRole(ctx, "' OR 1=1 --", alice.ID, alice.WorkspaceID, now)
			return err
		},
	} {
		if err := check(); !errors.Is(err, domain.ErrSessionNotFound) {
			t.Errorf("%s: %v, want ErrSessionNotFound", name, err)
		}
	}
	list, err := f.stores.Sessions.ListSessions(ctx, alice.ID, now)
	if err != nil || len(list) != 2 || list[0].ID != a2 || list[0].ClientIP != "192.0.2.1" {
		t.Fatalf("alice's sessions = %+v, %v (newest first)", list, err)
	}

	// Revoking one session ends exactly that one, once, and is audited.
	if err := f.stores.Sessions.RevokeSession(ctx, a1, bob.ID, domain.SessionRevokedByUser, now); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("revoking another user's session = %v", err)
	}
	if err := f.stores.Sessions.RevokeSession(ctx, a1, alice.ID, domain.SessionRevokedLogout, now); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Sessions.GetSessionRole(ctx, a1, alice.ID, alice.WorkspaceID, now); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("a revoked session still works: %v", err)
	}
	if err := f.stores.Sessions.RevokeSession(ctx, a1, alice.ID, domain.SessionRevokedLogout, now); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("revoking twice = %v", err)
	}
	if _, err := f.stores.Sessions.GetSessionRole(ctx, a2, alice.ID, alice.WorkspaceID, now); err != nil {
		t.Fatalf("revoking one session ended another: %v", err)
	}
	countAudit := func(action string) int {
		var n int
		if err := f.stores.DB.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM audit_events WHERE action = ?`,
			`SELECT COUNT(*) FROM audit_events WHERE action = $1`), action).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	if countAudit(domain.AuditSessionRevoked) != 1 {
		t.Fatal("session revocation was not audited once")
	}

	// Active sessions are bounded: the oldest are revoked past the limit.
	for i := range domain.MaxActiveSessionsPerUser {
		newSession(bob, now.Add(time.Duration(i+1)*time.Second), time.Hour)
	}
	if list, _ := f.stores.Sessions.ListSessions(ctx, bob.ID, now); len(list) != domain.MaxActiveSessionsPerUser {
		t.Fatalf("bob has %d active sessions, want the limit %d", len(list), domain.MaxActiveSessionsPerUser)
	}
	if _, err := f.stores.Sessions.GetSessionRole(ctx, b1, bob.ID, bob.WorkspaceID, now); !errors.Is(err, domain.ErrSessionNotFound) {
		t.Fatalf("the oldest session survived the limit: %v", err)
	}

	// Log out everywhere.
	if n, err := f.stores.Sessions.RevokeUserSessions(ctx, bob.ID, domain.SessionRevokedAll, now); err != nil || n != domain.MaxActiveSessionsPerUser {
		t.Fatalf("log out everywhere = %d, %v", n, err)
	}
	if countAudit(domain.AuditSessionsRevoked) != 1 {
		t.Fatal("log out everywhere was not audited")
	}

	// A password change stores the hash and ends every session at once.
	a3 := newSession(alice, now.Add(2*time.Second), time.Hour)
	newToken := func(user *domain.User, name string, ttl time.Duration) string {
		t.Helper()
		hash := fmt.Sprintf("%064x", sha256.Sum256([]byte(user.Username+name)))
		expires := now.Add(ttl)
		if err := f.stores.Access.CreateAPIToken(ctx, &domain.APIToken{UserID: user.ID, WorkspaceID: user.WorkspaceID, Name: name,
			Role: domain.RoleReader, TokenHash: hash, CreatedAt: now.Add(-2 * time.Hour), ExpiresAt: &expires}); err != nil {
			t.Fatal(err)
		}
		return hash
	}
	live, bobs := newToken(alice, "live", time.Hour), newToken(bob, "live", time.Hour)
	newToken(alice, "expired", -time.Hour) // neither counted nor revoked
	change, err := f.stores.Sessions.ChangePassword(ctx, alice.ID, "kept-hash", false, now)
	if err != nil || change != (domain.PasswordChange{RevokedSessions: 2, LiveTokens: 1}) {
		t.Fatalf("password change = %+v, %v; want alice's 2 active sessions revoked, 1 token left", change, err)
	}
	if _, err := f.stores.Access.ResolveAPIToken(ctx, live); err != nil {
		t.Fatalf("a password change ended a token nobody asked about: %v", err)
	}
	change, err = f.stores.Sessions.ChangePassword(ctx, alice.ID, "new-hash", true, now)
	if err != nil || change != (domain.PasswordChange{RevokedTokens: 1}) {
		t.Fatalf("password change with tokens = %+v, %v; want 1 token revoked", change, err)
	}
	if _, err := f.stores.Access.ResolveAPIToken(ctx, live); !errors.Is(err, domain.ErrAPITokenNotFound) {
		t.Fatalf("the token survived revokeTokens: %v", err)
	}
	if _, err := f.stores.Access.ResolveAPIToken(ctx, bobs); err != nil {
		t.Fatalf("another user's token was revoked: %v", err)
	}
	if countAudit(domain.AuditAPITokenRevoked) != 1 {
		t.Fatal("the revoked token was not audited once")
	}
	for _, id := range []string{a2, a3} {
		if _, err := f.stores.Sessions.GetSessionRole(ctx, id, alice.ID, alice.WorkspaceID, now); !errors.Is(err, domain.ErrSessionNotFound) {
			t.Fatalf("session %s survived the password change", id[:8])
		}
	}
	if stored, err := f.stores.Users.GetUserByUsername(ctx, "alice"); err != nil || stored.PasswordHash != "new-hash" {
		t.Fatalf("stored hash = %v", err)
	}
	if countAudit(domain.AuditPasswordChanged) != 2 {
		t.Fatal("the password change was not audited")
	}
	if _, err := f.stores.Sessions.ChangePassword(ctx, 999999, "x", true, now); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("password change for no user = %v", err)
	}

	// A long multi-byte user agent is cut without splitting a character
	// (PostgreSQL rejects invalid UTF-8).
	long := strings.Repeat("é", 300)
	id, _ := domain.NewSessionID()
	if _, err := f.stores.Sessions.CreateSession(ctx, domain.Session{ID: id, UserID: alice.ID, WorkspaceID: alice.WorkspaceID,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour), UserAgent: long}); err != nil {
		t.Fatalf("long user agent: %v", err)
	}
	list, _ = f.stores.Sessions.ListSessions(ctx, alice.ID, now)
	if len(list) != 1 || len(list[0].UserAgent) > 256 || !utf8.ValidString(list[0].UserAgent) {
		t.Fatalf("stored user agent = %q", fmt.Sprint(len(list[0].UserAgent)))
	}

	// The periodic prune removes ended sessions of every user, past the
	// history window, in bounded batches, and keeps the rest.
	pruner, ok := f.stores.Sessions.(domain.SessionPruner)
	if !ok {
		t.Fatal("session store does not implement SessionPruner")
	}
	if _, err := pruner.PruneSessions(ctx, now, 0); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("prune with no limit = %v", err)
	}
	// Created directly in the past: CreateSession would prune them itself.
	raw := f.raw(t)
	insert := func(user *domain.User, expires, revoked time.Time) string {
		t.Helper()
		id, _ := domain.NewSessionID()
		var revokedNS int64
		if !revoked.IsZero() {
			revokedNS = revoked.UnixNano()
		}
		if _, err := raw.ExecContext(ctx, f.pick(`INSERT INTO user_sessions
			(id, user_id, workspace_id, created_at_ns, expires_at_ns, revoked_at_ns, user_agent, client_ip)
			VALUES (?, ?, ?, ?, ?, ?, '', '')`, `INSERT INTO user_sessions
			(id, user_id, workspace_id, created_at_ns, expires_at_ns, revoked_at_ns, user_agent, client_ip)
			VALUES ($1, $2, $3, $4, $5, $6, '', '')`), id, user.ID, user.WorkspaceID,
			expires.Add(-time.Hour).UnixNano(), expires.UnixNano(), revokedNS); err != nil {
			t.Fatal(err)
		}
		return id
	}
	old := now.Add(-domain.SessionHistory - 24*time.Hour)
	recent := now.Add(-time.Hour)
	expiredOld := insert(alice, old, time.Time{})
	revokedOld := insert(bob, now.Add(24*time.Hour), old)
	expiredRecent := insert(alice, recent, time.Time{})
	n, err := pruner.PruneSessions(ctx, now.Add(-domain.SessionHistory), 1)
	if err != nil || n != 1 {
		t.Fatalf("first bounded prune = %d, %v; want 1", n, err)
	}
	if n, err = pruner.PruneSessions(ctx, now.Add(-domain.SessionHistory), 10); err != nil || n != 1 {
		t.Fatalf("second prune = %d, %v; want the other old session", n, err)
	}
	var left int
	for _, id := range []string{expiredOld, revokedOld} {
		if err := raw.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM user_sessions WHERE id = ?`, `SELECT COUNT(*) FROM user_sessions WHERE id = $1`), id).Scan(&left); err != nil || left != 0 {
			t.Fatalf("old session %s survived the prune", id[:8])
		}
	}
	if err := raw.QueryRowContext(ctx, f.pick(`SELECT COUNT(*) FROM user_sessions WHERE id = ?`, `SELECT COUNT(*) FROM user_sessions WHERE id = $1`), expiredRecent).Scan(&left); err != nil || left != 1 {
		t.Fatal("a recently ended session was pruned")
	}
}

// testPasswordChangeAuditsEveryRevokedToken: a token made while a password
// change is ending the tokens is either left alone or audited and counted like
// the others (128.20). Only PostgreSQL can make one then; SQLite has one
// writer at a time.
func testPasswordChangeAuditsEveryRevokedToken(t *testing.T, f *fixture) {
	if f.engine != store.EnginePostgres {
		t.Skip("SQLite has one writer at a time")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	now := time.Now().UTC()
	user, err := f.stores.Users.CreateUser(ctx, "carol", "carol@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	expires := now.Add(time.Hour)
	if err := f.stores.Access.CreateAPIToken(ctx, &domain.APIToken{UserID: user.ID, WorkspaceID: user.WorkspaceID, Name: "early",
		Role: domain.RoleReader, TokenHash: strings.Repeat("a", 64), CreatedAt: now, ExpiresAt: &expires}); err != nil {
		t.Fatal(err)
	}

	raw := f.raw(t)
	holder, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Rollback() }()
	// SHARE lets the change read the tokens and makes it wait to write them.
	if _, err := holder.ExecContext(ctx, `LOCK TABLE api_tokens IN SHARE MODE`); err != nil {
		t.Fatal(err)
	}
	type result struct {
		change domain.PasswordChange
		err    error
	}
	done := make(chan result, 1)
	go func() {
		change, err := f.stores.Sessions.ChangePassword(ctx, user.ID, "new-hash", true, now)
		done <- result{change, err}
	}()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := holder.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM pg_locks
			WHERE relation = 'api_tokens'::regclass AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := holder.ExecContext(ctx, `INSERT INTO api_tokens (user_id, workspace_id, name, role, token_hash, created_at, expires_at, environment_scoped)
		SELECT user_id, workspace_id, 'late', role, $1, created_at, expires_at, environment_scoped FROM api_tokens WHERE user_id = $2`,
		strings.Repeat("b", 64), user.ID); err != nil {
		t.Fatal(err)
	}
	if err := holder.Commit(); err != nil {
		t.Fatal(err)
	}
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	var revoked, audited int
	if err := raw.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM api_tokens WHERE user_id = $1 AND revoked_at IS NOT NULL),
		(SELECT COUNT(*) FROM audit_events WHERE action = $2)`, user.ID, string(domain.AuditAPITokenRevoked)).Scan(&revoked, &audited); err != nil {
		t.Fatal(err)
	}
	if audited != revoked || got.change.RevokedTokens != revoked {
		t.Fatalf("%d tokens revoked, %d audited, %d counted", revoked, audited, got.change.RevokedTokens)
	}
}

// A stronger hash of the same password replaces only the hash it was made for,
// and ends no session (145.18).
func testRenewPasswordHash(t *testing.T, f *fixture) {
	ctx, now := context.Background(), time.Now().UTC()
	user, err := f.stores.Users.CreateUser(ctx, "renew", "", "old-hash")
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.stores.Users.CreateUser(ctx, "other", "", "old-hash")
	if err != nil {
		t.Fatal(err)
	}
	id, err := domain.NewSessionID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.Sessions.CreateSession(ctx, domain.Session{ID: id, UserID: user.ID, WorkspaceID: domain.DefaultWorkspaceID,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	hash := func(name string) string {
		t.Helper()
		found, err := f.stores.Users.GetUserByUsername(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		return found.PasswordHash
	}
	if err := f.stores.Users.RenewPasswordHash(ctx, user.ID, "old-hash", "new-hash"); err != nil || hash("renew") != "new-hash" || hash("other") != "old-hash" {
		t.Fatalf("renewal = %v, hashes %q and %q", err, hash("renew"), hash("other"))
	}
	if active, err := f.stores.Sessions.ListSessions(ctx, user.ID, now); err != nil || len(active) != 1 {
		t.Fatalf("%d sessions after the renewal, %v; want the one there was", len(active), err)
	}
	// The password was changed after the sign-in read the old hash.
	if _, err := f.stores.Sessions.ChangePassword(ctx, user.ID, "changed-hash", false, now); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Users.RenewPasswordHash(ctx, user.ID, "new-hash", "late-hash"); err != nil || hash("renew") != "changed-hash" {
		t.Fatalf("a late renewal = %v and left %q, want the changed password", err, hash("renew"))
	}
	for _, wrong := range []func() error{
		func() error { return f.stores.Users.RenewPasswordHash(ctx, 0, "a", "b") },
		func() error { return f.stores.Users.RenewPasswordHash(ctx, other.ID, "", "b") },
		func() error { return f.stores.Users.RenewPasswordHash(ctx, other.ID, "old-hash", "") },
	} {
		if err := wrong(); !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("an incomplete renewal = %v", err)
		}
	}
}
