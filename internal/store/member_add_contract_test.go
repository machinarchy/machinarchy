package store_test

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func newMember(ws domain.WorkspaceID, name, email string, by int, hash string, ttl time.Duration) domain.NewMember {
	return domain.NewMember{WorkspaceID: ws, Username: name, Email: email, Role: domain.RoleOperator, CreatedBy: by,
		TokenHash: hash, ExpiresAt: time.Now().UTC().Add(ttl)}
}

func testAddMember(t *testing.T, f *fixture) {
	ctx := context.Background()
	owner := f.member(t, "alice", domain.RoleOwner)
	active := f.member(t, "carol", domain.RoleOperator) // has a password hash, so it is "active"
	ws := domain.DefaultWorkspaceID
	inv := f.stores.Invitations
	h1, h2, h3 := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)

	bad := newMember(ws, "x", "", owner.ID, h1, time.Hour)
	bad.Role = domain.RoleOwner
	if _, err := inv.AddMember(ctx, bad); !errors.Is(err, domain.ErrInvalidInput) {
		t.Fatalf("owner role error = %v, want ErrInvalidInput", err)
	}

	added, err := inv.AddMember(ctx, newMember(ws, "bob", "bob@example.test", owner.ID, h1, time.Hour))
	if err != nil || added.Role != domain.RoleOperator || added.ID == 0 {
		t.Fatalf("add = %+v, %v", added, err)
	}
	if _, err := inv.AddMember(ctx, newMember(ws, "BOB", "", owner.ID, h2, time.Hour)); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Errorf("duplicate username error = %v, want ErrUserAlreadyExists", err)
	}
	if _, err := inv.AddMember(ctx, newMember(ws, "other", "bob@example.test", owner.ID, h2, time.Hour)); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Errorf("duplicate email error = %v, want ErrUserAlreadyExists", err)
	}
	// A failed add leaves nothing behind (no account, no token).
	if _, err := f.stores.Users.GetUserByUsername(ctx, "other"); err == nil {
		t.Error("a failed add left an account")
	}

	// The account is a member but cannot sign in: its hash is the locked value.
	stored, err := f.stores.Users.GetUserByUsername(ctx, "bob")
	if err != nil || stored.PasswordHash != domain.LockedPasswordHash || stored.Role != domain.RoleOperator {
		t.Fatalf("stored = %+v, %v", stored, err)
	}
	// The list says who has not chosen a password yet, and only that.
	pending := func() map[string]bool {
		t.Helper()
		members, err := f.stores.Users.ListWorkspaceMembers(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, m := range members {
			found[m.Username] = m.Pending
		}
		return found
	}
	if got := pending(); !got["bob"] || got["alice"] || got["carol"] {
		t.Errorf("pending members = %v, want only bob", got)
	}
	// Add tokens are not invitations: they are not listed.
	if list, _ := inv.ListInvitations(ctx, ws); len(list) != 0 {
		t.Errorf("an activation token showed up as an invitation: %+v", list)
	}

	// The username must be the added one; a mismatch fails and keeps the token.
	if _, err := inv.AcceptInvitation(ctx, h1, "mallory", "newhash", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Fatalf("wrong username error = %v, want ErrInvitationInvalid", err)
	}
	if stored, _ := f.stores.Users.GetUserByUsername(ctx, "bob"); stored.PasswordHash != domain.LockedPasswordHash {
		t.Fatal("a wrong username changed the password")
	}

	// Reissue replaces the token: the old one stops working, the new one works once.
	if err := inv.ReissueMemberLink(ctx, ws, added.ID, owner.ID, h2, time.Now().UTC().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.AcceptInvitation(ctx, h1, "bob", "newhash", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Fatalf("old token error = %v, want ErrInvitationInvalid", err)
	}
	user, err := inv.AcceptInvitation(ctx, h2, "Bob", "newhash", time.Now())
	if err != nil || user.ID != added.ID || user.Role != domain.RoleOperator {
		t.Fatalf("activate = %+v, %v", user, err)
	}
	if stored, _ := f.stores.Users.GetUserByUsername(ctx, "bob"); stored.PasswordHash != "newhash" {
		t.Fatalf("password hash = %q, want the chosen one", stored.PasswordHash)
	}
	if pending()["bob"] {
		t.Error("bob is still pending after choosing a password")
	}
	if _, err := inv.AcceptInvitation(ctx, h2, "bob", "evil", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Fatalf("reused token error = %v, want ErrInvitationInvalid", err)
	}

	// A link can never reach a working account, whoever asks: active accounts,
	// owners, other workspaces and unknown users.
	for name, c := range map[string]struct {
		ws   domain.WorkspaceID
		id   int
		want error
	}{
		"activated member": {ws, added.ID, domain.ErrMemberActive},
		"working member":   {ws, active.ID, domain.ErrMemberActive},
		"owner":            {ws, owner.ID, domain.ErrMemberActive},
		"other workspace":  {4242, added.ID, domain.ErrUserNotFound},
		"unknown":          {ws, 9999, domain.ErrUserNotFound},
	} {
		if err := inv.ReissueMemberLink(ctx, c.ws, c.id, owner.ID, h3, time.Now().UTC().Add(time.Hour)); !errors.Is(err, c.want) {
			t.Errorf("reissue for %s = %v, want %v", name, err, c.want)
		}
	}
	if _, err := inv.AcceptInvitation(ctx, h3, "carol", "takeover", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Fatalf("a refused reissue left a usable token: %v", err)
	}
	if stored, _ := f.stores.Users.GetUserByUsername(ctx, "carol"); stored.PasswordHash != "hash" {
		t.Fatalf("a working account's password changed: %q", stored.PasswordHash)
	}

	// An expired activation token is refused and keeps the account locked.
	late, err := inv.AddMember(ctx, newMember(ws, "dave", "", owner.ID, strings.Repeat("4", 64), time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.AcceptInvitation(ctx, strings.Repeat("4", 64), "dave", "h", time.Now().Add(2*time.Hour)); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Errorf("expired token error = %v", err)
	}
	if stored, _ := f.stores.Users.GetUserByUsername(ctx, "dave"); stored.PasswordHash != domain.LockedPasswordHash || stored.ID != late.ID {
		t.Errorf("an expired token changed the account: %+v", stored)
	}

	// Removing a locked member removes its membership; its token can then do nothing.
	if err := f.stores.Users.RemoveWorkspaceMember(ctx, ws, late.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.AcceptInvitation(ctx, strings.Repeat("4", 64), "dave", "h", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
		t.Errorf("a removed member's token still works: %v", err)
	}

	var actions []string
	for _, e := range auditEvents(t, f, ws) {
		switch e.Action {
		case domain.AuditMemberAdded, domain.AuditMemberLinkReissued, domain.AuditMemberJoined:
			actions = append(actions, e.Action)
			for _, v := range e.Details {
				if strings.Contains(v, h1) || strings.Contains(v, h2) || strings.Contains(v, "newhash") {
					t.Errorf("%s detail leaks a secret: %v", e.Action, e.Details)
				}
			}
			if e.Action == domain.AuditMemberJoined && (e.ActorUsername != "bob" || e.Source != "onboarding") {
				t.Errorf("joined actor = %q source %q", e.ActorUsername, e.Source)
			}
		}
	}
	want := []string{domain.AuditMemberAdded, domain.AuditMemberLinkReissued, domain.AuditMemberJoined, domain.AuditMemberAdded}
	if strings.Join(actions, ",") != strings.Join(want, ",") {
		t.Errorf("audit actions = %v, want %v", actions, want)
	}
	if v, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !v.Valid {
		t.Errorf("audit chain = %+v, %v", v, err)
	}
}

// A removed member's name and email can be given to them again (F5). The new
// account is a new one: nothing of the old one comes back with it.
func testRemovedMemberComesBack(t *testing.T, f *fixture) {
	ctx := context.Background()
	owner := f.member(t, "alice", domain.RoleOwner)
	ws := domain.DefaultWorkspaceID
	inv := f.stores.Invitations
	h := func(c string) string { return strings.Repeat(c, 64) }
	add := func(name, email, hash string) (*domain.User, error) {
		return inv.AddMember(ctx, newMember(ws, name, email, owner.ID, hash, time.Hour))
	}
	remove := func(id int) {
		t.Helper()
		if err := f.stores.Users.RemoveWorkspaceMember(ctx, ws, id); err != nil {
			t.Fatal(err)
		}
	}
	invite := func(email, hash string) {
		t.Helper()
		if _, err := inv.CreateInvitation(ctx, domain.NewInvitation{WorkspaceID: ws, Email: email,
			Role: domain.RoleReader, InvitedBy: owner.ID, TokenHash: hash, ExpiresAt: time.Now().UTC().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}

	// Removed before activating: the old activation token and an old
	// invitation must not work, neither now nor for the account added again.
	bob, err := add("bob", "bob@example.test", h("1"))
	if err != nil {
		t.Fatal(err)
	}
	invite("bob@example.test", h("2"))
	remove(bob.ID)
	again, err := add("Bob", "BOB@example.test", h("3"))
	if err != nil {
		t.Fatalf("add a removed member again: %v", err)
	}
	if again.ID == bob.ID {
		t.Fatal("the removed account came back")
	}
	for name, hash := range map[string]string{"activation token": h("1"), "invitation": h("2")} {
		if _, err := inv.AcceptInvitation(ctx, hash, "bob", "stolen", time.Now()); !errors.Is(err, domain.ErrInvitationInvalid) {
			t.Errorf("old %s error = %v, want ErrInvitationInvalid", name, err)
		}
	}
	if _, err := inv.AcceptInvitation(ctx, h("3"), "bob", "oldhash", time.Now()); err != nil {
		t.Fatal(err)
	}

	// Removed after activating: invited by email, they may take the old name.
	remove(again.ID)
	invite("bob@example.test", h("4"))
	invited, err := inv.AcceptInvitation(ctx, h("4"), "bob", "newhash", time.Now())
	if err != nil {
		t.Fatalf("invite a removed member again: %v", err)
	}
	stored, err := f.stores.Users.GetUserByUsername(ctx, "bob")
	if err != nil || stored.ID != invited.ID || stored.ID == again.ID || stored.PasswordHash != "newhash" {
		t.Fatalf("stored = %+v, %v; want only the new account", stored, err)
	}
	var oldHash string
	if err := f.raw(t).QueryRowContext(ctx, f.pick(`SELECT password_hash FROM users WHERE id = ?`,
		`SELECT password_hash FROM users WHERE id = $1`), again.ID).Scan(&oldHash); err != nil || oldHash != domain.LockedPasswordHash {
		t.Errorf("old account password hash = %q, %v; it must be kept and locked", oldHash, err)
	}

	// An invitee cannot take the name of someone else who was removed, and a
	// member who is still here keeps both name and email.
	carol, err := add("carol", "carol@example.test", h("5"))
	if err != nil {
		t.Fatal(err)
	}
	remove(carol.ID)
	invite("mallory@example.test", h("6"))
	if _, err := inv.AcceptInvitation(ctx, h("6"), "carol", "x", time.Now()); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Errorf("invitee taking a removed name error = %v, want ErrUserAlreadyExists", err)
	}
	if _, err := add("bob", "", h("7")); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Errorf("add over a member error = %v, want ErrUserAlreadyExists", err)
	}

	// The trail still names who joined, and says which account was replaced.
	var named, replaced bool
	for _, event := range auditEvents(t, f, ws) {
		named = named || (event.Action == domain.AuditMemberJoined && event.ActorUserID == again.ID && strings.EqualFold(event.ActorUsername, "bob"))
		replaced = replaced || (event.Action == domain.AuditMemberJoined && event.Details["replaces_user_id"] == strconv.Itoa(again.ID))
	}
	if !named || !replaced {
		t.Errorf("audit trail: old actor named = %v, replacement recorded = %v", named, replaced)
	}
	if v, err := f.stores.Audit.VerifyAuditChain(ctx, ws); err != nil || !v.Valid {
		t.Errorf("audit chain = %+v, %v", v, err)
	}
}
