package assignments

import (
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// maxDecisionNames bounds the hosts and rules named in one table cell.
const maxDecisionNames = 3

func newAssignmentDecisionsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "decisions NAME",
		Short: "Show what enforcing config policies allowed or blocked",
		Long: "Lists the decisions made when hosts of an assignment were about to be changed and an enforcing config policy\n" +
			"covered them, newest first: where it was decided, whether it was allowed, which hosts were blocked and by which\n" +
			"rules. The latest 100 are kept, and a decision that repeats is listed once, with the time it was first made.\n" +
			"-o json shows every host, revision and violating item.",
		Example: "  machinarchy assignments decisions web-motd\n  machinarchy assignments decisions web-motd -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			policies, err := shared.PolicyClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), configurations, args[0])
			if err != nil {
				return err
			}
			decisions, err := policies.ListConfigPolicyDecisions(command.Context(), a.ID)
			if err != nil {
				return shared.PolicyError("list config policy decisions", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(decisions)
			}
			if len(decisions) == 0 {
				shared.WriteLine(command.OutOrStdout(), "No decisions: no enforcing config policy has covered a change of "+sanitize.Line(a.Name)+".")
				return nil
			}
			rows := make([][]string, len(decisions))
			for i, d := range decisions {
				rows[i] = []string{shared.ScheduleTime(d.DecidedAt), sanitize.Line(d.Path), sanitize.Line(d.Outcome),
					blockedHosts(d), decisionRules(d)}
			}

			return printer.Table([]string{"DECIDED", "PATH", "OUTCOME", "BLOCKED HOSTS", "POLICIES AND RULES"}, rows)
		},
	}
}

// blockedHosts says how many of the hosts were blocked, and names the first.
func blockedHosts(d api.ConfigPolicyDecision) string {
	var names []string
	for _, host := range d.Hosts {
		if host.Blocked {
			names = append(names, sanitize.Line(host.Name))
		}
	}
	count := fmt.Sprintf("%d of %d", len(names), len(d.Hosts))
	if len(names) == 0 {
		return count
	}

	return count + ": " + shortList(names, ", ")
}

// decisionRules names the broken rules of a blocked decision, and the
// revisions evaluated of an allowed one.
func decisionRules(d api.ConfigPolicyDecision) string {
	var named []string
	for _, p := range d.Policies {
		switch {
		case p.NotEvaluated:
			named = append(named, fmt.Sprintf("%s r%d cannot be read", sanitize.Line(p.Name), p.Revision))
		case len(d.Violations) == 0:
			named = append(named, fmt.Sprintf("%s r%d", sanitize.Line(p.Name), p.Revision))
		}
	}
	for _, v := range d.Violations {
		rule := fmt.Sprintf("%s r%d rule %s", sanitize.Line(v.Name), v.Revision, sanitize.Line(v.RuleID))
		if !slices.Contains(named, rule) {
			named = append(named, rule)
		}
	}

	return shortList(named, "; ")
}

func shortList(values []string, separator string) string {
	if more := len(values) - maxDecisionNames; more > 0 {
		return strings.Join(values[:maxDecisionNames], separator) + fmt.Sprintf(" and %d more", more)
	}

	return strings.Join(values, separator)
}
