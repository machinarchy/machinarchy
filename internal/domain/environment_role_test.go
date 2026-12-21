package domain

import (
	"errors"
	"testing"
)

func TestRoleInEnvironment(t *testing.T) {
	tests := []struct {
		name      string
		workspace Role
		env       map[int]Role
		id        int
		want      Role
	}{
		{"no environment role keeps the workspace role", RoleReader, nil, 1, RoleReader},
		{"environment role raises a reader", RoleReader, map[int]Role{1: RoleOperator}, 1, RoleOperator},
		{"other environment is unaffected", RoleReader, map[int]Role{1: RoleOperator}, 2, RoleReader},
		{"environment role never lowers", RoleOperator, map[int]Role{1: RoleReader}, 1, RoleOperator},
		{"owner stays owner", RoleOwner, map[int]Role{1: RoleReader}, 1, RoleOwner},
		{"invalid workspace role gets only the environment role", "", map[int]Role{1: RoleReader}, 1, RoleReader},
		{"nothing valid gives nothing", "", nil, 1, ""},
	}
	for _, tc := range tests {
		if got := RoleInEnvironment(tc.workspace, tc.env, tc.id); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
	if ValidEnvironmentRole(RoleOwner) || !ValidEnvironmentRole(RoleOperator) || !ValidEnvironmentRole(RoleReader) || ValidEnvironmentRole("") {
		t.Error("ValidEnvironmentRole: only operator and reader are valid")
	}
}

func TestPrincipalEnvironmentRoles(t *testing.T) {
	member := Principal{UserID: 1, WorkspaceID: 1, Role: RoleReader, EnvironmentRoles: map[int]Role{1: RoleOperator}}
	if !member.AllowsIn(PermissionRunsExecute, 1) || member.AllowsIn(PermissionRunsExecute, 2) || member.AllowsIn(PermissionRunsExecute, 0) {
		t.Error("an environment role must raise only its own environment")
	}
	if !member.AllowsSomewhere(PermissionRunsExecute) || member.AllowsSomewhere(PermissionRunsElevate) {
		t.Error("AllowsSomewhere must follow the environment roles, and never grant owner permissions")
	}
	if got := member.MissingEnvironments(PermissionRunsExecute, 2, 1, 3, 2, 0); len(got) != 3 || got[0] != 0 || got[1] != 2 || got[2] != 3 {
		t.Errorf("MissingEnvironments = %v, want [0 2 3]", got)
	}
	token := Principal{UserID: 1, WorkspaceID: 1, Role: RoleReader, APITokenID: 5, EnvironmentRoles: map[int]Role{1: RoleOperator}}
	if token.AllowsIn(PermissionRunsExecute, 1) || token.AllowsSomewhere(PermissionRunsExecute) {
		t.Error("an API token must not take environment roles")
	}
	err := &EnvironmentRoleError{Names: []string{"production"}}
	if !errors.Is(err, ErrPermissionDenied) || !errors.Is(err, ErrEnvironmentRoleMissing) {
		t.Error("the error must match ErrPermissionDenied and ErrEnvironmentRoleMissing")
	}
}

func TestScopedTokenPrincipal(t *testing.T) {
	scoped := Principal{UserID: 1, WorkspaceID: 1, Role: RoleOperator, APITokenID: 5,
		TokenEnvironments: map[int]Role{1: RoleOperator, 2: RoleReader}}
	if !scoped.Scoped() || !scoped.SeesEnvironment(1) || !scoped.SeesEnvironment(2) || scoped.SeesEnvironment(3) || scoped.SeesEnvironment(0) {
		t.Error("a scoped token sees exactly its listed environments")
	}
	if !scoped.AllowsIn(PermissionRunsExecute, 1) || scoped.AllowsIn(PermissionRunsExecute, 2) || scoped.AllowsIn(PermissionInventoryRead, 3) {
		t.Error("a scoped token holds its role per listed environment and nothing elsewhere, whatever its own role says")
	}
	if got := scoped.MissingEnvironments(PermissionRunsExecute, 1, 2, 3); len(got) != 2 || got[0] != 2 || got[1] != 3 {
		t.Errorf("MissingEnvironments = %v, want [2 3]", got)
	}
	if !scoped.AllowsSomewhere(PermissionRunsExecute) {
		t.Error("AllowsSomewhere must see the operator environment")
	}
	reader := scoped
	reader.TokenEnvironments = map[int]Role{2: RoleReader}
	if reader.AllowsSomewhere(PermissionRunsExecute) {
		t.Error("a token that is a reader everywhere cannot run anywhere, though its role says operator")
	}
	// Scoped to nothing (every listed environment was deleted): sees and may do nothing.
	empty := scoped
	empty.TokenEnvironments = map[int]Role{}
	if !empty.Scoped() || empty.SeesEnvironment(1) || empty.AllowsSomewhere(PermissionInventoryRead) {
		t.Error("an empty scope must not widen to every environment")
	}
	// Not scoped, or not a token: everything is visible.
	open := Principal{UserID: 1, WorkspaceID: 1, Role: RoleOperator, APITokenID: 5}
	member := Principal{UserID: 1, WorkspaceID: 1, Role: RoleReader, TokenEnvironments: map[int]Role{}}
	if open.Scoped() || !open.SeesEnvironment(9) || member.Scoped() || !member.SeesEnvironment(9) {
		t.Error("only an API token with an allow-list is scoped")
	}
}
