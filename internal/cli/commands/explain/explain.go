package explain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// maxExplainDesired bounds the line of one desired item; -o json has it whole.
const maxExplainDesired = 200

// NewExplainCommand says why a Host or a configuration item is as it is.
func NewExplainCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "explain",
		Short: "Say why a host or a configuration item is as it is",
		Long: "Shows, per assignment and host: why anything failed, was skipped or is held back, the last apply, the last plan,\n" +
			"what is desired and who changed it. It reads stored results and asks nothing of the hosts.\n\n" +
			"What differs on a host, and messages from it, are shown only to those who may run programs. Audit events need\n" +
			"an owner's login session.\n\n" +
			"Exit code: 0 whatever the explanation says; use -o json to read it in a script.",
		Example: "  machinarchy explain host web-01\n  machinarchy explain item web-motd motd",
		Args:    cobra.NoArgs,
		RunE:    func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	command.AddCommand(newExplainHostCommand(f), newExplainItemCommand(f))
	shared.CompleteChildren(command, shared.CompleteHostNames(f), "host")
	shared.CompleteChildren(command, shared.CompleteAssignmentNames(f), "item")

	return command
}

func newExplainHostCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "host NAME",
		Short:   "Explain every assignment of a host",
		Example: "  machinarchy explain host web-01\n  machinarchy explain host web-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			host, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			explanation, err := configurations.ExplainHost(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("explain host: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(explanation)
			}
			if len(explanation.Entries) == 0 {
				shared.WriteLine(command.OutOrStdout(), "No assignment matches, planned or applied on this host.")
			}
			showExplanation(command.OutOrStdout(), shared.NewPeople(command.Context(), f, client), explanation)

			return nil
		},
	}
}

func newExplainItemCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "item ASSIGNMENT ITEM",
		Short:   "Explain one item of an assignment on its hosts",
		Example: "  machinarchy explain item web-motd motd",
		Args:    cobra.ExactArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not an assignment name or ID", sanitize.Line(args[0]))
			}
			// Item IDs have the same syntax, and this one goes into the path.
			if !target.GroupRef(args[1]) {
				return clierr.Usagef("%q is not an item ID", sanitize.Line(args[1]))
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			explanation, err := configurations.ExplainConfigItem(command.Context(), args[0], args[1])
			var apiErr *api.Error
			if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
				return clierr.Newf(clierr.ExitNotFound, "machinarchy assignments show "+args[0],
					"no item %q in an assignment %q", args[1], args[0])
			}
			if err != nil {
				return fmt.Errorf("explain item: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(explanation)
			}
			if len(explanation.Entries) == 0 {
				shared.WriteLine(command.OutOrStdout(), "The assignment matches no host and has planned none.")
			}
			showExplanation(command.OutOrStdout(), shared.NewPeople(command.Context(), f, client), explanation)

			return nil
		},
	}
}

// explainClass says in words what a class that is not a result's error class
// means. Others, also from a newer server, are shown as they are.
func explainClass(class string) string {
	switch class {
	case "not_matched":
		return "the assignment no longer matches this host"
	case "targets_unresolved":
		return "the assignment's hosts cannot be resolved"
	case "not_planned":
		return "no recent plan includes this host"
	case "output_expired":
		return "output retention cleared the results"
	case "check_refused":
		return "the drift check was refused"
	case "pending_approval":
		return "waits for approval"
	case "suspended":
		return "enforcement is suspended"
	case "paused":
		return "enforcement is paused"
	}

	return sanitize.Line(class)
}

func explainState(state, errorClass string) string {
	if errorClass != "" {
		return sanitize.Line(state) + ": " + sanitize.Line(errorClass)
	}

	return sanitize.Line(state)
}

// showExplanation prints an explanation for people, the reasons first. Every
// string in it comes from the server or a host and is sanitized.
//
//nolint:gocognit // predates the limit; split when next reworked
func showExplanation(out io.Writer, people *shared.People, explanation *api.Explanation) {
	for i, entry := range explanation.Entries {
		if i > 0 {
			shared.WriteLine(out, "")
		}
		a := entry.Assignment
		shared.WriteLine(out, fmt.Sprintf("%s: assignment %s (%s, version %d)",
			sanitize.Line(entry.HostName), sanitize.Line(a.Name), sanitize.Line(a.Mode), a.Version))
		shared.WriteLine(out, fmt.Sprintf("Revision %d published %s by %s; assignment changed %s by %s",
			entry.Revision.Number, shared.LocalTime(entry.Revision.CreatedAt), people.Name(entry.Revision.CreatedBy),
			shared.LocalTime(a.UpdatedAt), people.Name(a.UpdatedBy)))

		if len(entry.Reasons) > 0 {
			shared.WriteLine(out, "")
			shared.WriteLine(out, "Why:")
		}
		for _, r := range entry.Reasons {
			line := "  " + sanitize.Line(r.Source)
			if r.ItemID != "" {
				line += ", item " + sanitize.Line(r.ItemID)
			}
			line += ": " + explainClass(r.Class)
			if r.Message != "" {
				line += ", " + sanitize.Line(r.Message)
			}
			if len(r.BlockedBy) > 0 {
				line += " (blocked by " + sanitize.Line(strings.Join(r.BlockedBy, ", ")) + ")"
			}
			shared.WriteLine(out, line)
		}

		if apply := entry.LastApply; apply != nil {
			shared.WriteLine(out, "")
			shared.WriteLine(out, fmt.Sprintf("Last apply: %s", explainState(apply.Host.State, apply.Host.ErrorClass)))
			shared.WriteLine(out, fmt.Sprintf("  plan %s, revision %d, run %s, %s by %s", sanitize.Line(apply.PlanID), apply.Revision,
				sanitize.Line(apply.Host.OperationID), shared.LocalTime(apply.CreatedAt), people.Actor(apply.CreatedBy)))
			for _, item := range apply.Host.Items {
				shared.WriteApplyItem(out, item)
			}
		}
		if plan := entry.LastPlan; plan != nil {
			shared.WriteLine(out, "")
			shared.WriteLine(out, fmt.Sprintf("Last plan: %s", explainState(plan.Host.State, plan.Host.ErrorClass)))
			shared.WriteLine(out, fmt.Sprintf("  plan %s, revision %d, %s by %s", sanitize.Line(plan.ID), plan.Revision,
				shared.LocalTime(plan.CreatedAt), people.Actor(plan.CreatedBy)))
			for _, item := range plan.Host.Items {
				shared.WritePlanItem(out, item)
			}
		}

		if entry.TextHidden {
			shared.WriteLine(out, "")
			shared.WriteHiddenItems(out, entry.Items)
		}
		if len(entry.Desired) > 0 {
			shared.WriteLine(out, "")
			shared.WriteLine(out, "Desired:")
		}
		for _, item := range entry.Desired {
			encoded, err := json.Marshal(item)
			if err != nil { // not for a map of decoded JSON
				continue
			}
			line := []rune(sanitize.Line(string(encoded)))
			if len(line) > maxExplainDesired {
				line = append(line[:maxExplainDesired], []rune("... (cut; see -o json)")...)
			}
			shared.WriteLine(out, "  "+string(line))
		}

		if len(a.Events) > 0 {
			shared.WriteLine(out, "")
			shared.WriteLine(out, "Audit events of the assignment:")
		}
		shared.WriteAuditLines(out, people, a.Events)
	}
	if explanation.Truncated {
		shared.WriteLine(out, "")
		shared.WriteLine(out, "More exist than are listed here.")
	}
}
