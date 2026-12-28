package resource

import (
	"testing"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestRuleEnvironment(t *testing.T) {
	for _, tc := range []struct {
		name string
		rule domain.TargetRule
		want string
	}{
		{"equals", domain.TargetRule{Selector: "environment=staging,tier=web"}, "staging"},
		{"anywhere in the selector", domain.TargetRule{Selector: "tier=web, environment == staging"}, "staging"},
		{"a set of one", domain.TargetRule{Selector: "environment in (staging)"}, "staging"},
		{"it narrows groups", domain.TargetRule{Groups: []string{"web"}, Selector: "environment=staging"}, "staging"},
		{"an exclusion does not widen it", domain.TargetRule{Selector: "environment=staging", Exclude: []string{"web-1"}}, "staging"},
		{"a host by name may be anywhere", domain.TargetRule{Selector: "environment=staging", Include: []string{"db-1"}}, ""},
		{"a pattern", domain.TargetRule{Selector: "environment=stag*"}, ""},
		{"a set of two", domain.TargetRule{Selector: "environment in (staging,production)"}, ""},
		{"not that one", domain.TargetRule{Selector: "environment!=production"}, ""},
		{"any", domain.TargetRule{Selector: "environment"}, ""},
		{"no environment", domain.TargetRule{Selector: "tier=web"}, ""},
		{"every host", domain.TargetRule{All: true}, ""},
		{"no rule", domain.TargetRule{}, ""},
	} {
		if got := RuleEnvironment(tc.rule); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
}
