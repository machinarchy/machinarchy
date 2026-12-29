package configs

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newConfigsValidateCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "validate FILE",
		Short: "Check a configuration file without storing it",
		Long: "Sends the file to the server, which checks it as create and publish do. Nothing is stored and no host is\n" +
			"contacted, so it does not say whether a host would accept the change: a plan does. Needs the same rights as\n" +
			"create. The exit code is 0 for a file that create would accept and 2 for one it refuses; any other code\n" +
			"means that the file was not checked.",
		Example:           "  machinarchy configs validate motd.yaml\n  cat motd.yaml | machinarchy configs validate -",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: shared.CompleteFile,
		RunE: func(command *cobra.Command, args []string) error {
			document, err := readConfiguration(command, f, args[0])
			if err != nil {
				return err
			}
			client, err := publishClient(command, f, document.Document)
			if err != nil {
				return err
			}
			check, err := client.ValidateConfiguration(command.Context(), document)
			if err != nil {
				if len(document.Files) > 0 {
					return textError(f, "check "+sanitize.Line(args[0]), document, err)
				}

				return shared.ValidationError(args[0], document.Document, err)
			}

			return shared.PrintStored(command, f, check, fmt.Sprintf("%s is valid: %s. Nothing was stored.",
				sanitize.Line(args[0]), shared.Plural(check.Items, "item")))
		},
	}
}
