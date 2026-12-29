package trace

import (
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

// NewTraceCommand traces an applied change to its revision and the people
// behind it.
func NewTraceCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "trace",
		Short: "Trace an applied change to its revision and who made it",
		Long: "Shows the configuration revision behind a change and who published it, who requested the plan, and every\n" +
			"apply of that plan with its runs, hosts and approval decisions. Audit events need an owner's login session.",
		Example: "  machinarchy trace run r-4k2p9x1a\n  machinarchy trace plan 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args:    cobra.NoArgs,
		RunE:    func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	command.AddCommand(newTracePlanCommand(f), newTraceRunCommand(f))
	shared.CompleteChildren(command, shared.CompletePlanIDs(f), "plan")
	shared.CompleteChildren(command, shared.CompleteRunIDs(f), "run")

	return command
}

func newTracePlanCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "plan PLAN-ID",
		Short:   "Trace a plan and every apply of it",
		Example: "  machinarchy trace plan 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10\n  machinarchy trace plan 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			// The ID goes into the path.
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not a plan ID", sanitize.Line(args[0]))
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			provenance, err := configurations.ConfigPlanProvenance(command.Context(), args[0])

			return showTrace(command.OutOrStdout(), shared.NewPeople(command.Context(), f, client), printer, provenance, err,
				"no applied or current plan "+sanitize.Line(args[0]))
		},
	}
}

func newTraceRunCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "run RUN-ID",
		Short:   "Trace the change a run applied",
		Example: "  machinarchy trace run r-4k2p9x1a",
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
			id, err := shared.ResolveRunID(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			provenance, err := configurations.RunProvenance(command.Context(), id)

			return showTrace(command.OutOrStdout(), shared.NewPeople(command.Context(), f, client), printer, provenance, err,
				"run "+shared.ShortRunID(id)+" did not apply a configuration, or does not exist")
		},
	}
}

// showTrace prints the answer to either trace command; notFound says what a
// 404 means for it.
func showTrace(out io.Writer, people *shared.People, printer *output.Printer, provenance *api.Provenance, err error, notFound string) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
		return clierr.Newf(clierr.ExitNotFound, "", "%s", notFound)
	}
	if err != nil {
		return fmt.Errorf("trace: %w", err)
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(provenance)
	}
	writeTrace(out, people, provenance)

	return nil
}

// writeTrace prints a provenance for people, from the revision to the hosts.
// Every string in it comes from the server and is sanitized.
func writeTrace(out io.Writer, people *shared.People, p *api.Provenance) {
	r := p.Revision
	shared.WriteLine(out, fmt.Sprintf("Revision %d of configuration %s", r.Number, sanitize.Line(r.ConfigurationID)))
	shared.WriteLine(out, "  sha256 "+sanitize.Line(r.SHA256))
	if r.CreatedBy == 0 {
		shared.WriteLine(out, "  publisher not recorded: the configuration was deleted")
	} else {
		shared.WriteLine(out, fmt.Sprintf("  published %s by %s", shared.LocalTime(r.CreatedAt), people.Name(r.CreatedBy)))
	}
	if source := r.Source; source != nil {
		shared.WriteLine(out, "  reported source "+sanitize.Line(source.Commit))
		shared.WriteLine(out, "    "+sanitize.Line(source.Path)+" in "+sanitize.Line(source.Repository))
	}
	if review := r.Review; review != nil {
		shared.WriteLine(out, "  reported review "+sanitize.Line(review.URL))
		shared.WriteLine(out, "    approved by "+sanitize.Line(strings.Join(review.Approvers, ", ")))
	}
	shared.WriteLine(out, fmt.Sprintf("Plan %s for assignment %s", sanitize.Line(p.Plan.ID), sanitize.Line(p.AssignmentID)))
	shared.WriteLine(out, fmt.Sprintf("  requested %s by %s", shared.LocalTime(p.Plan.CreatedAt), people.Actor(p.Plan.CreatedBy)))

	if len(p.Applies) == 0 {
		shared.WriteLine(out, "")
		shared.WriteLine(out, "The plan was never applied.")
	}
	for _, apply := range p.Applies {
		shared.WriteLine(out, "")
		line := fmt.Sprintf("Applied %s by %s", shared.LocalTime(apply.CreatedAt), people.Actor(apply.CreatedBy))
		if apply.RolloutID != "" {
			line += ", rollout " + sanitize.Line(apply.RolloutID)
		}
		if apply.WorkflowRunID != "" {
			line += ", workflow run " + sanitize.Line(apply.WorkflowRunID)
		}
		shared.WriteLine(out, line)
		for _, run := range apply.Operations {
			shared.WriteLine(out, fmt.Sprintf("  run %s  %s", sanitize.Line(run.ID), sanitize.Line(run.State)))
			writeApproval(out, people, run.Approval)
			for _, host := range run.Hosts {
				shared.WriteLine(out, fmt.Sprintf("    %s: %s", sanitize.Line(host.Name), sanitize.Line(host.State)))
			}
		}
	}

	if len(p.Events) > 0 {
		shared.WriteLine(out, "")
		shared.WriteLine(out, "Audit events:")
		shared.WriteAuditLines(out, people, p.Events)
	} else if !p.AuditIncluded {
		shared.WriteLine(out, "")
		shared.WriteLine(out, "Audit events need an owner's login session.")
	}
	if p.Truncated {
		shared.WriteLine(out, "")
		shared.WriteLine(out, "More exist than are listed here.")
	}
}

// writeApproval prints how a run was let go on; approval is nil when it needed nobody.
func writeApproval(out io.Writer, people *shared.People, approval *api.OperationApproval) {
	switch {
	case approval == nil:
	case approval.Decision == "":
		shared.WriteLine(out, "    waits for approval")
	case approval.DecidedByUserID == 0 || approval.DecidedAt == nil:
		shared.WriteLine(out, "    approval "+sanitize.Line(approval.Decision))
	default:
		shared.WriteLine(out, fmt.Sprintf("    %s %s by %s", sanitize.Line(approval.Decision),
			shared.LocalTime(*approval.DecidedAt), people.Name(approval.DecidedByUserID)))
		if approval.Note != "" {
			shared.WriteLine(out, "    "+sanitize.Line(approval.Note))
		}
	}
}
