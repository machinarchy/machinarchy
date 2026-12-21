package domain

import "testing"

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
