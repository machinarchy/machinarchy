package domain

import (
	"strings"
	"testing"
)

func TestDescribeRoles(t *testing.T) {
	t.Parallel()
	in := func(pairs ...string) []MemberEnvironmentRole {
		var out []MemberEnvironmentRole
		for i := 0; i < len(pairs); i += 2 {
			out = append(out, MemberEnvironmentRole{EnvironmentID: i + 1, Environment: pairs[i], Role: Role(pairs[i+1])})
		}
		return out
	}
	for want, got := range map[string]string{
		"a reader":                          DescribeRoles(RoleReader, nil),
		"an owner":                          DescribeRoles(RoleOwner, nil),
		"a reader, and operator in staging": DescribeRoles(RoleReader, in("staging", "operator")),
		"a reader, and operator in staging and test": DescribeRoles(RoleReader, in("staging", "operator", "test", "operator")),
		"a reader, and operator in a, b and c":       DescribeRoles(RoleReader, in("a", "operator", "b", "operator", "c", "operator")),
		// A role that raises nothing is not named.
		"an operator": DescribeRoles(RoleOperator, in("staging", "operator", "test", "reader")),
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestRefusal(t *testing.T) {
	t.Parallel()
	staging := []MemberEnvironmentRole{{EnvironmentID: 2, Environment: "staging", Role: RoleOperator}}
	reader := Principal{UserID: 1, WorkspaceID: 1, Role: RoleReader}
	member := reader
	member.EnvironmentRoles = map[int]Role{2: RoleOperator}
	token := reader
	token.APITokenID = 3
	missing := &EnvironmentRoleError{Names: []string{"production"}, Permission: PermissionRunsExecute}

	for name, c := range map[string]struct {
		method, route string
		who           Principal
		roles         []MemberEnvironmentRole
		err           error
		want          string
	}{
		"a reader runs": {"POST", "/api/v1/managed/operations", reader, nil, ErrPermissionDenied,
			"This needs the operator role. You are a reader. An owner can change that."},
		"the form of the router": {"DELETE", "/api/v1/managed/hosts/:id", reader, nil, ErrPermissionDenied,
			"This needs the operator role. You are a reader. An owner can change that."},
		"work for everywhere": {"POST", "/api/v1/managed/groups", member, staging, ErrPermissionDenied,
			"This needs the operator role in the whole workspace. You are a reader, and operator in staging. An owner can change that."},
		"owners only": {"POST", "/api/v1/managed/operations/:id/approve", member, staging, ErrPermissionDenied,
			"This needs the owner role. You are a reader, and operator in staging. An owner can change that."},
		"an environment": {"POST", "/api/v1/managed/operations", member, staging, missing,
			"This needs the operator role there. You are a reader, and operator in staging. An owner can change that."},
		// The role is not what refused these, or the caller is no person.
		"has the role somewhere": {"POST", "/api/v1/managed/operations", member, staging, ErrPermissionDenied, ""},
		"an API token":           {"POST", "/api/v1/managed/operations", token, nil, ErrPermissionDenied, ""},
		"a route in no line":     {"POST", "/api/v1/nothing", reader, nil, ErrPermissionDenied, ""},
	} {
		if got := Refusal(c.method, c.route, c.who, c.roles, c.err); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

// No route stands in two lines, and every line says something.
func TestRightsListsEachRouteOnce(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	for _, line := range Rights() {
		if line.Text == "" || len(line.Routes) == 0 || strings.HasSuffix(line.Text, ".") {
			t.Errorf("line %+v", line)
		}
		for _, route := range line.Routes {
			if seen[routeKey(route)] {
				t.Errorf("%s stands in two lines", route)
			}
			seen[routeKey(route)] = true
		}
	}
}
