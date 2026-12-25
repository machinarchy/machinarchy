package templates

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newValidateCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "validate FILE",
		Short: "Check a template file without storing it",
		Long: "Sends the file to the server, which checks it as create and publish do. Nothing is stored or run. It does\n" +
			"not say whether the program may run: the execution setting and allow list are checked when a run starts.\n" +
			"Needs runs:execute, as create does. The exit code is 0 for a file that create would accept and 2 for one it\n" +
			"refuses; any other code means that the file was not checked.",
		Example:           "  machinarchy templates validate restart.yaml\n  cat restart.yaml | machinarchy templates validate -",
		Args:              cobra.ExactArgs(1),
		ValidArgsFunction: shared.CompleteFile,
		RunE: func(command *cobra.Command, args []string) error {
			spec, err := readSpec(command, args[0])
			if err != nil {
				return err
			}
			client, err := templateClient(command, f)
			if err != nil {
				return err
			}
			check, err := client.ValidateRunTemplate(command.Context(), spec)
			if err != nil {
				return shared.ValidationError(args[0], "", err)
			}
			message := "no parameters"
			if len(check.Parameters) > 0 {
				message = shared.Plural(len(check.Parameters), "parameter") + " (" + sanitize.Line(strings.Join(check.Parameters, ", ")) + ")"
			}

			return shared.PrintStored(command, f, check, fmt.Sprintf("%s is valid: %s. Nothing was stored.", sanitize.Line(args[0]), message))
		},
	}
}
