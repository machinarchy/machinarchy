package hosts

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newHostsDriftCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "drift NAME",
		Short: "Show what the drift checks of the assignments found on a host",
		Long: "Shows, per assignment that matched the host in its latest check, whether the host is compliant, drifted, could not\n" +
			"be observed, or was checked against an assignment that changed since. It asks nothing of the host.\n\n" +
			"Exit code: 0 whatever the checks found; read the state, or use -o json.",
		Example: "  machinarchy hosts drift web-01\n  machinarchy hosts drift web-01 -o json",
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
			drift, err := configurations.GetHostDrift(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read host drift: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(drift)
			}
			state := shared.DriftClass(drift.State)
			if len(drift.Assignments) == 0 {
				shared.WriteLine(command.OutOrStdout(), "No drift check has found this host.")

				return nil
			}
			shared.WriteLine(command.OutOrStdout(), fmt.Sprintf("%s: %s (%s)", sanitize.Line(host.Metadata.Name), state, shared.DriftSummary(state)))
			rows := make([][]string, 0, len(drift.Assignments))
			for _, entry := range drift.Assignments {
				checked := "-"
				if entry.CheckedAt != nil {
					checked = shared.ScheduleTime(*entry.CheckedAt)
				}
				rows = append(rows, []string{sanitize.Line(entry.AssignmentName), shared.DriftClass(entry.State), shared.ValueOrDash(sanitize.Line(entry.ErrorClass)),
					shared.ValueOrDash(sanitize.Line(strings.Join(entry.DriftedItems, ", "))), checked})
			}
			if err := printer.Table([]string{"ASSIGNMENT", "STATE", "ERROR", "DRIFTED ITEMS", "CHECKED"}, rows); err != nil {
				return err
			}
			for _, entry := range drift.Assignments {
				if entry.Local != nil && (entry.Local.CatalogSuspended || entry.Local.NotConverging) {
					shared.WriteLine(command.OutOrStdout(), fmt.Sprintf("%s: agent-local convergence %s", sanitize.Line(entry.AssignmentName), shared.LocalState(*entry.Local)))
				}
			}

			return nil
		},
	}
}
