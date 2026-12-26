package configs

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
)

func newConfigsDiffCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "diff NAME [FROM [TO]]",
		Short: "Show which lines changed between two revisions",
		Long: "Compares the documents of two revisions as YAML: - is only in FROM, + only in TO. Without TO it takes the\n" +
			"latest revision, without FROM the one before it. Who published or reviewed a revision is not compared.\n" +
			"The exit code is 0 whether or not they differ; with -o json, read same.",
		Example: "  machinarchy configs diff motd\n  machinarchy configs diff motd 2 5\n  machinarchy configs diff motd -o json",
		Args:    cobra.RangeArgs(1, 3),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, client, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			configuration, err := shared.FindConfiguration(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			from, to, err := shared.ComparedRevisions(args[1:], configuration.LatestRevision)
			if err != nil {
				return err
			}
			var documents [2]any
			for i, number := range [2]uint64{from, to} {
				revision, err := client.GetConfigurationRevision(command.Context(), configuration.ID, number)
				if err != nil {
					return fmt.Errorf("read revision %d: %w", number, err)
				}
				if revision.TextHidden {
					return clierr.Newf(clierr.ExitAuth, "ask an owner to run it, or for the role operator", "%s", shared.TextHiddenNote)
				}
				documents[i] = revision.Document
			}
			comparison, err := shared.CompareRevisions(configuration.Name, from, to, documents[0], documents[1])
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
