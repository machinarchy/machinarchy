package shared

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// LocalTime writes a time for people, in the time zone of this computer like
// every other time the CLI shows. -o json and yaml keep the server's.
func LocalTime(t time.Time) string { return t.Local().Format("2006-01-02 15:04") }

// ruleText says where a rule reaches.
func RuleText(rule api.TargetRule) string {
	var parts []string
	if rule.All {
		parts = append(parts, "all hosts")
	}
	if len(rule.Groups) > 0 {
		parts = append(parts, "groups "+sanitize.Line(strings.Join(rule.Groups, ", ")))
	}
	if rule.Selector != "" {
		parts = append(parts, "tags "+sanitize.Line(rule.Selector))
	}
	if len(rule.Include) > 0 {
		parts = append(parts, "hosts "+Summarize(rule.Include, 10))
	}
	if len(rule.Exclude) > 0 {
		parts = append(parts, "except "+Summarize(rule.Exclude, 10))
	}

	return strings.Join(parts, "; ")
}

// targetRule reads --on, --group and --except in the active env into a rule. It
// also returns how many hosts the env has.
func TargetRule(ctx context.Context, client api.Client, renv RunEnv, on, except string, groups []string) (api.TargetRule, int, error) {
	var none api.TargetRule
	plan, err := target.Parse(on, except, renv.Scope.Env, groups...)
	if err != nil {
		return none, 0, err
	}
	var names []string
	envTotal := 0
	if plan.NeedsHosts() || renv.Scope.Env != "" {
		hosts, err := ListAllHosts(ctx, client, api.HostQuery{EnvironmentID: renv.EnvID})
		if err != nil {
			return none, 0, fmt.Errorf("list hosts: %w", err)
		}
		envTotal = len(hosts)
		for _, host := range hosts {
			names = append(names, host.Metadata.Name)
		}
	}
	rule, err := plan.Rule(names)
	if err != nil {
		return none, 0, notInEnv(ctx, client, renv, plan, err)
	}

	return rule, envTotal, nil
}
