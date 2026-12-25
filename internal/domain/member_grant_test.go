package domain

import "testing"

func TestRoleRaised(t *testing.T) {
	t.Parallel()
	order := []Role{RoleReader, RoleOperator, RoleOwner}
	for i, from := range order {
		for j, to := range order {
			if got := RoleRaised(from, to); got != (j > i) {
				t.Errorf("RoleRaised(%s, %s) = %v", from, to, got)
			}
		}
	}
	if RoleRaised(RoleReader, "admin") {
		t.Error("an unknown role is not higher")
	}
}
