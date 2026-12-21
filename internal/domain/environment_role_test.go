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
