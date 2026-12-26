package templates

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
)

func newDiffCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "diff NAME [FROM [TO]]",
		Short: "Show which lines changed between two revisions",
		Long: "Compares two revisions as YAML: - is only in FROM, + only in TO. Without TO it takes the latest revision,\n" +
			"without FROM the one before it. Needs runs:execute, as reading a revision does.\n" +
			"The exit code is 0 whether or not they differ; with -o json, read same.",
		Example: "  machinarchy templates diff restart\n  machinarchy templates diff restart 2 5",
		Args:    cobra.RangeArgs(1, 3),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := templateClient(command, f)
			if err != nil {
				return err
			}
			template, err := shared.FindRunTemplate(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			from, to, err := shared.ComparedRevisions(args[1:], template.LatestRevision)
			if err != nil {
				return err
			}
			var specs [2]any
			for i, number := range [2]uint64{from, to} {
				revision, err := client.GetRunTemplateRevision(command.Context(), template.ID, number)
				if err != nil {
					return fmt.Errorf("read revision %d: %w", number, err)
				}
				specs[i] = revision.Spec
			}
			comparison, err := shared.CompareRevisions(template.Name, from, to, specs[0], specs[1])
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(comparison)
			}
			comparison.Write(command.OutOrStdout())

			return nil
		},
	}
}
