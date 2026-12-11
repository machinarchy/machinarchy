package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// NewPoliciesCommand manages Config Policies (ADR-089).
func NewPoliciesCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "policies",
		Short: "Write rules about configurations and assignments",
		Long: "A config policy is a named list of numbered revisions that never change, each holding rules such as\n" +
			"\"nothing manages /etc/ssh\". A rule only reports: it never stops a change. Plans show the violations.\n" +
			"A revision may have a scope of environments and hosts; without one it covers every host.\n" +
			"Changing a config policy needs the owner's login.",
		Example: "  machinarchy policies\n  machinarchy policies test --file limits.yaml\n  machinarchy policies create limits --file limits.yaml\n  machinarchy policies show limits",
		Args:    cobra.NoArgs,
		RunE:    func(command *cobra.Command, _ []string) error { return listPolicies(command, f) },
	}
	command.AddCommand(newPoliciesShowCommand(f), newPoliciesRevisionsCommand(f), newPoliciesCreateCommand(f),
		newPoliciesPublishCommand(f), newPoliciesDeleteCommand(f), newPoliciesTestCommand(f))

	return command
}

func policyClient(command *cobra.Command, f *cli.Factory) (api.ConfigPolicyClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}
	policies, ok := client.(api.ConfigPolicyClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with config policies")
	}

	return policies, nil
}

// policyError names the refusal of a server that predates config policies.
func policyError(action string, err error) error {
	if notFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no config policies (it may predate them)")
	}

	return fmt.Errorf("%s: %w", action, err)
}

// findPolicy reads one config policy by name or ID.
func findPolicy(ctx context.Context, client api.ConfigPolicyClient, ref string) (*api.ConfigPolicy, error) {
	// Config policy names have the syntax of group names.
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a config policy name or ID", sanitize.Line(ref))
	}
	policy, err := client.GetConfigPolicy(ctx, ref)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy policies",
			"no config policy %q (a server older than config policies answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read config policy: %w", err)
	}

	return policy, nil
}

func listPolicies(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := policyClient(command, f)
	if err != nil {
		return err
	}
	policies, err := collect(func(cursor string) (api.Page[api.ConfigPolicy], error) {
		return client.ListConfigPolicies(command.Context(), cursor)
	})
	if err != nil {
		return policyError("list config policies", err)
	}
	slices.SortFunc(policies, func(a, b api.ConfigPolicy) int { return strings.Compare(a.Name, b.Name) })
	if printer.Format() != output.FormatTable {
		return printer.Document(policies)
	}
	if f.Config().Quiet() {
		names := make([]string, len(policies))
		for i, policy := range policies {
			names[i] = sanitize.Line(policy.Name)
		}

		return printer.IDs(names)
	}
	if len(policies) == 0 {
		writeLine(command.OutOrStdout(), "No config policies yet. Create one with: machinarchy policies create NAME --file FILE")

		return nil
	}
	rows := make([][]string, len(policies))
	for i, p := range policies {
		rows[i] = []string{sanitize.Line(p.Name), fmt.Sprint(p.LatestRevision), scheduleTime(p.CreatedAt)}
	}

	return printer.Table([]string{"NAME", "REVISION", "CREATED"}, rows)
}

// policyView is a config policy with one of its revisions.
type policyView struct {
	api.ConfigPolicy `yaml:",inline"`
	Revision         *api.ConfigPolicyRevision `json:"revision" yaml:"revision"`
}

func newPoliciesShowCommand(f *cli.Factory) *cobra.Command {
	var number uint64
	command := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a config policy and the rules of one revision",
		Example: "  machinarchy policies show limits\n  machinarchy policies show limits --revision 2 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			policy, err := findPolicy(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			wanted := number
			if !command.Flags().Changed("revision") {
				wanted = policy.LatestRevision
			}
			revision, err := client.GetConfigPolicyRevision(command.Context(), policy.ID, wanted)
			if err != nil {
				return fmt.Errorf("read revision %d: %w", wanted, err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(policyView{ConfigPolicy: *policy, Revision: revision})
			}
			document, err := json.MarshalIndent(revision.Document, "", "  ")
			if err != nil {
				return err
			}
			out := command.OutOrStdout()
			row := func(label, value string) { writeLine(out, fmt.Sprintf("%-11s%s", label, value)) }
			row("Name", sanitize.Line(policy.Name))
			row("ID", sanitize.Line(policy.ID))
			row("Revision", fmt.Sprintf("%d of %d", revision.Number, policy.LatestRevision))
			row("SHA-256", sanitize.Line(revision.SHA256))
			row("Published", fmt.Sprintf("%s by user %d", scheduleTime(revision.CreatedAt), revision.CreatedBy))
			writeLine(out, sanitize.Text(string(document)))

			return nil
		},
	}
	command.Flags().Uint64Var(&number, "revision", 0, "Revision number to show (default the latest)")

	return command
}

func newPoliciesRevisionsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "revisions NAME",
		Short:   "List the revisions of a config policy",
		Example: "  machinarchy policies revisions limits",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			policy, err := findPolicy(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			revisions, err := collect(func(cursor string) (api.Page[api.ConfigPolicyRevision], error) {
				return client.ListConfigPolicyRevisions(command.Context(), policy.ID, cursor)
			})
			if err != nil {
				return fmt.Errorf("list revisions: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(revisions)
			}
			if f.Config().Quiet() {
				numbers := make([]string, len(revisions))
				for i, revision := range revisions {
					numbers[i] = fmt.Sprint(revision.Number)
				}

				return printer.IDs(numbers)
			}
			rows := make([][]string, len(revisions))
			for i, r := range revisions {
				rows[i] = []string{fmt.Sprint(r.Number), scheduleTime(r.CreatedAt), fmt.Sprintf("user %d", r.CreatedBy)}
			}

			return printer.Table([]string{"REVISION", "PUBLISHED", "BY"}, rows)
		},
	}
}

func newPoliciesCreateCommand(f *cli.Factory) *cobra.Command {
	var file string
	command := &cobra.Command{
		Use:     "create NAME --file FILE",
		Short:   "Create a config policy with its first revision",
		Example: "  machinarchy policies create limits --file limits.yaml\n  cat limits.yaml | machinarchy policies create limits --file -",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q cannot be a config policy name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(args[0]))
			}
			document, err := readDocument(command, file)
			if err != nil {
				return err
			}
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			policy, err := client.CreateConfigPolicy(command.Context(), args[0], document)
			if err != nil {
				return policyError("create config policy", err)
			}

			return printStored(command, f, policy, fmt.Sprintf("Created config policy %s, revision %d.",
				sanitize.Line(policy.Name), policy.LatestRevision))
		},
	}
	command.Flags().StringVar(&file, "file", "", "YAML or JSON document, or - for standard input")

	return command
}

func newPoliciesPublishCommand(f *cli.Factory) *cobra.Command {
	var file string
	var expected uint64
	command := &cobra.Command{
		Use:   "publish NAME --file FILE",
		Short: "Publish a new revision of a config policy",
		Long:  "Adds a revision.\n--expected-revision refuses the publish when someone else published since you looked.",
		Example: "  machinarchy policies publish limits --file limits.yaml\n" +
			"  machinarchy policies publish limits --file limits.yaml --expected-revision 3",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			document, err := readDocument(command, file)
			if err != nil {
				return err
			}
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			policy, err := findPolicy(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			latest := policy.LatestRevision
			if command.Flags().Changed("expected-revision") {
				latest = expected
			}
			revision, err := client.PublishConfigPolicyRevision(command.Context(), policy.ID, latest, document)
			if err != nil {
				return policyError("publish revision", err)
			}

			return printStored(command, f, revision, fmt.Sprintf("Published revision %d of %s.", revision.Number, sanitize.Line(policy.Name)))
		},
	}
	command.Flags().StringVar(&file, "file", "", "YAML or JSON document, or - for standard input")
	command.Flags().Uint64Var(&expected, "expected-revision", 0, "Latest revision you saw (default the latest now)")

	return command
}

func newPoliciesDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "delete NAME",
		Short:   "Delete a config policy and all its revisions",
		Example: "  machinarchy policies delete limits",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			policy, err := findPolicy(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation(fmt.Sprintf("Delete config policy %q and all its revisions?", sanitize.Line(policy.Name))); err != nil {
				return err
			}
			if err := client.DeleteConfigPolicy(command.Context(), policy.ID, policy.LatestRevision); err != nil {
				return policyError("delete config policy", err)
			}
			writeLine(command.OutOrStdout(), "Deleted config policy "+sanitize.Line(policy.Name)+".")

			return nil
		},
	}
}

func newPoliciesTestCommand(f *cli.Factory) *cobra.Command {
	var file string
	command := &cobra.Command{
		Use:   "test --file FILE",
		Short: "Show what a config policy document would block, without publishing it",
		Long: "Checks a document, as it would be published, against every assignment as it is now and lists the\n" +
			"violations and the hosts that would be blocked if it were enforced. Nothing is stored or changed.",
		Example: "  machinarchy policies test --file limits.yaml\n  cat limits.yaml | machinarchy policies test -f - -o json",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			document, err := readDocument(command, file)
			if err != nil {
				return err
			}
			client, err := policyClient(command, f)
			if err != nil {
				return err
			}
			result, err := client.TestConfigPolicy(command.Context(), document)
			if err != nil {
				return policyError("test config policy", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(result)
			}

			return printPolicyTest(command, printer, result)
		},
	}
	command.Flags().StringVarP(&file, "file", "f", "", "YAML or JSON document, or - for standard input")

	return command
}

// printPolicyTest writes one row per violation and says what the answer left
// out.
func printPolicyTest(command *cobra.Command, printer *output.Printer, result *api.ConfigPolicyTestResult) error {
	out := command.OutOrStdout()
	writeLine(out, fmt.Sprintf("%d of %d assignments would have hosts blocked.", result.BlockedAssignments, result.TotalAssignments))
	var rows [][]string
	for _, a := range result.Assignments {
		for _, v := range a.Violations {
			names := make([]string, len(a.BlockedHosts))
			for i, host := range a.BlockedHosts {
				names[i] = sanitize.Line(host.Name)
			}
			hosts := strings.Join(names, ", ")
			if more := a.TotalBlockedHosts - len(names); more > 0 {
				hosts += fmt.Sprintf(" and %d more", more)
			}
			rows = append(rows, []string{sanitize.Line(a.Name), sanitize.Line(v.RuleID), sanitize.Line(v.Check),
				sanitize.Line(v.ItemID), hosts})
		}
		if more := a.TotalViolations - len(a.Violations); more > 0 {
			rows = append(rows, []string{sanitize.Line(a.Name), fmt.Sprintf("and %d more violations", more), "", "", ""})
		}
	}
	if len(rows) > 0 {
		if err := printer.Table([]string{"ASSIGNMENT", "RULE", "CHECK", "ITEM", "BLOCKED HOSTS"}, rows); err != nil {
			return err
		}
	}
	if result.MoreAssignments > 0 {
		writeLine(out, fmt.Sprintf("%d assignments are not listed.", result.MoreAssignments))
	}

	return nil
}
