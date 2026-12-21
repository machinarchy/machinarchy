package store_test

import (
	"context"
	"errors"
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func testMemberEnvironmentRoles(t *testing.T, f *fixture) {
	ctx := context.Background()
	ws := domain.DefaultWorkspaceID
	f.member(t, "alice", domain.RoleOwner)
	bob := f.member(t, "bob", domain.RoleReader)
	staging := &domain.Environment{WorkspaceID: ws, Name: "staging-roles"}
	if err := f.stores.Environments.CreateEnvironment(ctx, staging); err != nil {
		t.Fatal(err)
	}
	foreign := &domain.Environment{WorkspaceID: f.newWorkspace(t, "roles-other"), Name: "foreign-roles"}
	if err := f.stores.Environments.CreateEnvironment(ctx, foreign); err != nil {
		t.Fatal(err)
	}
	users := f.stores.Users

	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID, domain.RoleOwner); !errors.Is(err, domain.ErrEnvironmentRoleInvalid) {
		t.Errorf("owner environment role error = %v, want ErrEnvironmentRoleInvalid", err)
	}
	if err := users.SetMemberEnvironmentRole(ctx, ws, 9999, staging.ID, domain.RoleOperator); !errors.Is(err, domain.ErrUserNotFound) {
		t.Errorf("unknown member error = %v, want ErrUserNotFound", err)
	}
	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, foreign.ID, domain.RoleOperator); !errors.Is(err, domain.ErrEnvironmentNotFound) {
		t.Errorf("another workspace's environment error = %v, want ErrEnvironmentNotFound", err)
	}

	before := len(auditEvents(t, f, ws))
	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID, domain.RoleOperator); err != nil {
		t.Fatalf("set: %v", err)
	}
	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID, domain.RoleOperator); err != nil {
		t.Fatalf("set again: %v", err)
	}
	roles, err := users.MemberEnvironmentRoles(ctx, ws, bob.ID)
	if err != nil || roles[staging.ID] != domain.RoleOperator || len(roles) != 1 {
		t.Fatalf("roles = %v, %v; want staging=operator", roles, err)
	}
	// The workspace role is the default; the environment role only raises it.
	if got := domain.RoleInEnvironment(domain.RoleReader, roles, staging.ID); got != domain.RoleOperator {
		t.Errorf("role in staging = %q, want operator", got)
	}
	if got := domain.RoleInEnvironment(domain.RoleReader, roles, 12345); got != domain.RoleReader {
		t.Errorf("role elsewhere = %q, want reader", got)
	}
	events := auditEvents(t, f, ws)
	if len(events) != before+1 {
		t.Fatalf("audit events = %d, want %d (a repeated set records nothing)", len(events), before+1)
	}
	last := events[len(events)-1]
	if last.Action != domain.AuditMemberEnvironmentRoleChanged || last.Details["environment"] != "staging-roles" ||
		last.Details["previous_role"] != "none" || last.Details["new_role"] != "operator" {
		t.Errorf("audit event = %+v", last)
	}

	members, err := users.ListWorkspaceMembers(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		switch m.UserID {
		case bob.ID:
			if len(m.EnvironmentRoles) != 1 || m.EnvironmentRoles[0].Environment != "staging-roles" || m.EnvironmentRoles[0].Role != domain.RoleOperator {
				t.Errorf("bob environment roles = %+v", m.EnvironmentRoles)
			}
		default:
			if m.EnvironmentRoles == nil || len(m.EnvironmentRoles) != 0 {
				t.Errorf("%s environment roles = %#v, want empty", m.Username, m.EnvironmentRoles)
			}
		}
	}

	if err := users.ClearMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID); err != nil {
		t.Fatalf("clear: %v", err)
	}
	if err := users.ClearMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID); err != nil {
		t.Fatalf("clear again: %v", err)
	}
	if roles, _ := users.MemberEnvironmentRoles(ctx, ws, bob.ID); len(roles) != 0 {
		t.Errorf("roles after clear = %v", roles)
	}
	if got := len(auditEvents(t, f, ws)); got != before+2 {
		t.Errorf("audit events = %d, want %d", got, before+2)
	}

	// A role goes with its environment and with its member.
	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, staging.ID, domain.RoleReader); err != nil {
		t.Fatal(err)
	}
	if err := f.stores.Environments.DeleteEnvironment(ctx, ws, staging.ID); err != nil {
		t.Fatalf("delete environment: %v", err)
	}
	if roles, _ := users.MemberEnvironmentRoles(ctx, ws, bob.ID); len(roles) != 0 {
		t.Errorf("roles after the environment was deleted = %v", roles)
	}
	again := &domain.Environment{WorkspaceID: ws, Name: "staging-roles-2"}
	if err := f.stores.Environments.CreateEnvironment(ctx, again); err != nil {
		t.Fatal(err)
	}
	if err := users.SetMemberEnvironmentRole(ctx, ws, bob.ID, again.ID, domain.RoleOperator); err != nil {
		t.Fatal(err)
	}
	if err := users.RemoveWorkspaceMember(ctx, ws, bob.ID); err != nil {
		t.Fatal(err)
	}
	if roles, _ := users.MemberEnvironmentRoles(ctx, ws, bob.ID); len(roles) != 0 {
		t.Errorf("roles after the member was removed = %v", roles)
	}
}
