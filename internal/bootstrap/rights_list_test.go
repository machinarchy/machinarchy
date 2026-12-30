package bootstrap

import (
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// The list of who may do what says about each route what the authorization
// matrix says, and every route that needs a sign-in is in one of its lines.
func TestRightsListMatchesTheMatrix(t *testing.T) {
	t.Parallel()
	listed := map[string]domain.RightsLine{}
	for _, line := range domain.Rights() {
		for _, route := range line.Routes {
			listed[route] = line
		}
	}
	for route, who := range matrix {
		line, ok := listed[route]
		switch who {
		case writers:
			if !ok || line.Needs != domain.RoleOperator {
				t.Errorf("%s needs an operator, the list says %+v", route, line)
			}
		case ownerOnly, ownerHuman:
			if !ok || line.Needs != domain.RoleOwner {
				t.Errorf("%s needs an owner, the list says %+v", route, line)
			}
		case authenticated, readers, humans:
			if !ok || line.Needs != domain.RoleReader {
				t.Errorf("%s is for everybody, the list says %+v", route, line)
			}
		case public:
			if ok {
				t.Errorf("%s needs no sign-in, the list says %q", route, line.Text)
			}
		}
	}
	if len(listed) == 0 {
		t.Fatal("the list is empty")
	}
	for route := range listed {
		if _, ok := matrix[route]; !ok {
			t.Errorf("the list names %s, which is no route", route)
		}
	}
}

// The line of a route says where the role is needed as the environment verdicts
// do: a route that a role in one environment opens is not a line for the whole
// workspace, and the other way round.
func TestRightsListMatchesTheEnvironmentVerdicts(t *testing.T) {
	t.Parallel()
	for _, line := range domain.Rights() {
		for _, route := range line.Routes {
			verdict, ok := environmentVerdicts[route]
			if !ok || line.Needs != domain.RoleOperator {
				continue
			}
			if opens := verdict.rows != ""; opens == (line.Where == domain.RightsInWorkspace) {
				t.Errorf("%s: the line says %s, the environment verdict is %+v", route, line.Where, verdict)
			}
		}
	}
}
