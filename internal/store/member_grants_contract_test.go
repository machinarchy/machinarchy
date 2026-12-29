package store_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// grantsOf lists all grants of the default workspace as "account<-granter".
func grantsOf(t *testing.T, f *fixture) []string {
	t.Helper()
	grants, err := f.stores.MemberGrants.ListMemberGrants(context.Background(), domain.DefaultWorkspaceID, time.Time{})
	if err != nil {
		t.Fatalf("list member grants: %v", err)
	}
	out := make([]string, 0, len(grants))
	for _, grant := range grants {
		out = append(out, fmt.Sprintf("%s<-%s", grant.Username, grant.GrantedByName))
	}
	return out
}

// Who set up an account is written with the change itself (ADR-122 §1, §5):
// when it is added, when it accepts an invitation and when its role goes up.
func testMemberGrants(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	inv, users := f.stores.Invitations, f.stores.Users
	hash := func(c string) string { return strings.Repeat(c, 64) }
	want := func(step string, grants ...string) {
		t.Helper()
		if got := grantsOf(t, f); fmt.Sprint(got) != fmt.Sprint(grants) {
			t.Fatalf("%s: grants = %v, want %v", step, got, grants)
		}
	}
	setRole := func(id int, role domain.Role, by int) {
		t.Helper()
		if err := users.UpdateWorkspaceMemberRole(ctx, ws, id, role, by); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := f.stores.MemberGrants.FirstAccountCreatedAt(ctx); err == nil {
		t.Error("a server without accounts has no first account; want an error")
	}

	// The first owner and an account that registered itself were set up by nobody.
	creator, ok := users.(interface {
		CreateOwner(ctx context.Context, username, email, passwordHash string) (*domain.User, error)
	})
	if !ok {
		t.Fatal("the user store cannot create the first owner")
	}
	anna, err := creator.CreateOwner(ctx, "anna", "anna@example.test", "h")
	if err != nil {
		t.Fatal(err)
	}
	self, err := users.CreateUser(ctx, "self", "self@example.test", "h")
	if err != nil {
		t.Fatal(err)
	}
	want("first owner and self-registered")

	// Added by an owner: when it is added, not when it is activated.
	before := time.Now().UTC()
	ben, err := inv.AddMember(ctx, newMember(ws, "ben", "", anna.ID, hash("1"), time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	want("added", "ben<-anna")
	if _, err := inv.AddMember(ctx, newMember(ws, "ben", "", anna.ID, hash("2"), time.Hour)); !errors.Is(err, domain.ErrUserAlreadyExists) {
		t.Fatalf("adding a taken name = %v", err)
	}
	if _, err := inv.AcceptInvitation(ctx, hash("1"), "ben", "h", time.Now().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	grants, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, time.Time{})
	if err != nil || len(grants) != 1 {
		t.Fatalf("grants = %+v, %v", grants, err)
	}
	if g := grants[0]; g.UserID != ben.ID || g.GrantedBy != anna.ID || g.GrantedAt.Before(before) || g.GrantedAt.After(time.Now()) {
		t.Fatalf("grant = %+v; want ben by anna, at the time of adding", g)
	}

	// Invited: nothing until it is accepted, then with the time of the acceptance.
	if _, err := inv.CreateInvitation(ctx, newInvite(ws, "cleo@example.test", ben.ID, hash("3"), 48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	want("invited", "ben<-anna")
	accepted := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second)
	cleo, err := inv.AcceptInvitation(ctx, hash("3"), "cleo", "h", accepted)
	if err != nil {
		t.Fatal(err)
	}
	want("accepted", "ben<-anna", "cleo<-ben")
	since, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, accepted)
	if err != nil || len(since) != 1 || since[0].UserID != cleo.ID || !since[0].GrantedAt.Equal(accepted) {
		t.Fatalf("grants since the acceptance = %+v, %v; want cleo at %s", since, err, accepted)
	}
	if later, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, accepted.Add(time.Nanosecond)); err != nil || len(later) != 0 {
		t.Fatalf("grants after the last one = %+v, %v", later, err)
	}

	// An invitation that names nobody gives no grant, never one by user 0.
	if _, err := inv.CreateInvitation(ctx, newInvite(ws, "dan@example.test", anna.ID, hash("4"), time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, `UPDATE member_onboarding SET created_by = NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.AcceptInvitation(ctx, hash("4"), "dan", "h", time.Now()); err != nil {
		t.Fatal(err)
	}
	want("invited by nobody", "ben<-anna", "cleo<-ben")

	// Only a role that goes up counts.
	setRole(self.ID, domain.RoleReader, anna.ID)
	want("same role", "ben<-anna", "cleo<-ben")
	setRole(ben.ID, domain.RoleReader, cleo.ID)
	want("lower role", "ben<-anna", "cleo<-ben")
	setRole(self.ID, domain.RoleOperator, 0)
	want("raised by nobody", "ben<-anna", "cleo<-ben")
	setRole(self.ID, domain.RoleOwner, ben.ID)
	want("raised", "self<-ben", "ben<-anna", "cleo<-ben")
	setRole(ben.ID, domain.RoleOperator, cleo.ID)
	want("reader to operator", "self<-ben", "ben<-anna", "ben<-cleo", "cleo<-ben")

	// The same person again moves the time forward, and never back.
	setRole(ben.ID, domain.RoleReader, anna.ID)
	again := time.Now().UTC()
	setRole(ben.ID, domain.RoleOwner, anna.ID)
	moved, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, again)
	if err != nil || len(moved) != 2 || moved[0].UserID != ben.ID || moved[0].GrantedBy != anna.ID {
		t.Fatalf("grants since ben was raised again = %+v, %v; want ben by anna, and cleo's from tomorrow", moved, err)
	}
	future := f.pick(`UPDATE member_grants SET granted_at = ? WHERE user_id = ? AND granted_by = ?`,
		`UPDATE member_grants SET granted_at = $1 WHERE user_id = $2 AND granted_by = $3`)
	if _, err := f.stores.DB.ExecContext(ctx, future, "2999-01-01T00:00:00.000000000Z", ben.ID, anna.ID); err != nil {
		t.Fatal(err)
	}
	setRole(ben.ID, domain.RoleReader, anna.ID)
	setRole(ben.ID, domain.RoleOwner, anna.ID)
	if late, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, accepted.Add(time.Hour)); err != nil || len(late) != 1 {
		t.Fatalf("a clock that went back moved the time back: %+v, %v", late, err)
	}

	// A refused or rolled back change leaves no grant.
	all := []string{"self<-ben", "ben<-anna", "ben<-cleo", "cleo<-ben"}
	if err := users.UpdateWorkspaceMemberRole(ctx, ws, 9999, domain.RoleOwner, anna.ID); !errors.Is(err, domain.ErrUserNotFound) {
		t.Fatalf("raising an unknown member = %v", err)
	}
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events RENAME TO audit_events_away`); err != nil {
		t.Fatal(err)
	}
	raiseErr := users.UpdateWorkspaceMemberRole(ctx, ws, cleo.ID, domain.RoleOwner, anna.ID)
	_, addErr := inv.AddMember(ctx, newMember(ws, "eve", "", anna.ID, hash("5"), time.Hour))
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events_away RENAME TO audit_events`); err != nil {
		t.Fatal(err)
	}
	if raiseErr == nil || addErr == nil {
		t.Fatalf("a change without its audit event succeeded: raise %v, add %v", raiseErr, addErr)
	}
	want("rolled back", all...)

	// Losing an owner is remembered, and nothing else is (ADR-123 §6).
	owners := func(step string, count int, lost bool) {
		t.Helper()
		got, at, err := f.stores.MemberGrants.CountOwners(ctx, ws)
		if err != nil || got != count || at.IsZero() == lost || lost && time.Since(at).Abs() > time.Minute {
			t.Fatalf("%s: %d owners, lost at %s, %v; want %d, lost %v", step, got, at, err, count, lost)
		}
	}
	forget := func() {
		t.Helper()
		if _, err := f.stores.DB.ExecContext(ctx, `UPDATE workspaces SET owner_lost_at = NULL`); err != nil {
			t.Fatal(err)
		}
	}
	forget()
	setRole(cleo.ID, domain.RoleOperator, 0)
	setRole(cleo.ID, domain.RoleReader, 0)
	setRole(self.ID, domain.RoleOwner, 0)
	owners("no owner lost", 3, false)
	if err := users.UpdateWorkspaceMemberRole(ctx, ws, self.ID, domain.RoleReader, 0); err != nil {
		t.Fatal(err)
	}
	owners("an owner made a reader", 2, true)
	forget()

	// Removing a member keeps the grants the account got and gave.
	if err := users.RemoveWorkspaceMember(ctx, ws, ben.ID); err != nil {
		t.Fatal(err)
	}
	owners("an owner removed", 1, true)
	want("removed", all...)
	// The same name again is another account; the old one keeps its rows.
	if _, err := inv.AddMember(ctx, newMember(ws, "ben", "", anna.ID, hash("6"), time.Hour)); err != nil {
		t.Fatal(err)
	}
	old := fmt.Sprintf("ben (removed %d)", ben.ID)
	want("added again", "self<-"+old, old+"<-anna", old+"<-cleo", "cleo<-"+old, "ben<-anna")

	// Another workspace sees none of it.
	if other, err := f.stores.MemberGrants.ListMemberGrants(ctx, f.newWorkspace(t, "other"), time.Time{}); err != nil || len(other) != 0 {
		t.Fatalf("grants of another workspace = %+v, %v", other, err)
	}

	first, err := f.stores.MemberGrants.FirstAccountCreatedAt(ctx)
	if err != nil || !first.Equal(anna.CreatedAt) {
		t.Fatalf("first account = %s, %v; want anna's %s", first, err, anna.CreatedAt)
	}
}

// Demoting the last owner is refused and leaves no trace.
func testMemberGrantLastOwner(t *testing.T, f *fixture) {
	ctx := context.Background()
	anna := f.member(t, "anna", domain.RoleOwner)
	ben := f.member(t, "ben", domain.RoleOperator)
	if err := f.stores.Users.UpdateWorkspaceMemberRole(ctx, domain.DefaultWorkspaceID, anna.ID, domain.RoleReader, ben.ID); !errors.Is(err, domain.ErrLastOwner) {
		t.Fatalf("demoting the last owner = %v, want ErrLastOwner", err)
	}
	if got := grantsOf(t, f); len(got) != 0 {
		t.Fatalf("grants = %v, want none", got)
	}
}

// Whoever gives out a new activation link can activate the account themselves,
// so it counts like adding it. A refused or rolled back link does not.
func testMemberGrantReissuedLink(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	inv := f.stores.Invitations
	anna, carl := f.member(t, "anna", domain.RoleOwner), f.member(t, "carl", domain.RoleOwner)
	ben, err := inv.AddMember(ctx, newMember(ws, "ben", "", carl.ID, strings.Repeat("1", 64), time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	reissue := func(id int) error {
		return inv.ReissueMemberLink(ctx, ws, id, anna.ID, strings.Repeat("2", 64), time.Now().Add(time.Hour))
	}
	want := func(step string, grants ...string) {
		t.Helper()
		if got := grantsOf(t, f); fmt.Sprint(got) != fmt.Sprint(grants) {
			t.Fatalf("%s: grants = %v, want %v", step, got, grants)
		}
	}

	if err := reissue(carl.ID); !errors.Is(err, domain.ErrMemberActive) {
		t.Fatalf("a link for an active account = %v, want ErrMemberActive", err)
	}
	want("refused", "ben<-carl")
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events RENAME TO audit_events_away`); err != nil {
		t.Fatal(err)
	}
	failed := reissue(ben.ID)
	if _, err := f.stores.DB.ExecContext(ctx, `ALTER TABLE audit_events_away RENAME TO audit_events`); err != nil {
		t.Fatal(err)
	}
	if failed == nil {
		t.Fatal("a link without its audit event was issued")
	}
	want("rolled back", "ben<-carl")

	before := time.Now().UTC()
	if err := reissue(ben.ID); err != nil {
		t.Fatal(err)
	}
	want("reissued", "ben<-anna", "ben<-carl")
	if since, err := f.stores.MemberGrants.ListMemberGrants(ctx, ws, before); err != nil || len(since) != 1 || since[0].GrantedBy != anna.ID {
		t.Fatalf("grants since the new link = %+v, %v; want anna's", since, err)
	}
}
