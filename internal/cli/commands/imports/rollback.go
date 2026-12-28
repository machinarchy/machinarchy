package imports

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

func newImportsRollbackCommand(f *cli.Factory, plan Planner) *cobra.Command {
	var o importOptions
	var to uint64
	command := &cobra.Command{
		Use:   "rollback NAME --to NUMBER",
		Short: "Bring the file of an earlier number in again",
		Long: "Brings the file of an earlier number in again, as a new number, with the same list and the same question as\n" +
			"machinarchy import. What was added since then stays, and is named. What the old file does not say stays as it is.\n\n" +
			"No server is changed: plan and apply the changed assignments as after an import. The server keeps the last 10\n" +
			"files; machinarchy imports show NAME  lists the numbers.",
		Example:     "  machinarchy imports rollback shop --to 3 --dry-run\n  machinarchy imports rollback shop --to 3\n  machinarchy imports rollback shop --to 3 --plan",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			name := args[0]
			switch {
			case !target.GroupRef(name):
				return clierr.Usagef("%q is not the name of an import", sanitize.Line(name))
			case to == 0:
				return clierr.Newf(clierr.ExitUsage, "machinarchy imports show "+name, "say which number: --to 3")
			case o.plan && f.DryRun():
				return errPlanOrDryRun
			}
			// The old file may name what only an owner may bring in.
			client, err := ownerImportClient(command.Context(), f)
			if err != nil {
				return err
			}
			send := func(ctx context.Context, request api.ImportRequest) (*api.ImportResult, error) {
				result, err := client.RollbackImport(ctx, name, api.ImportRollback{To: to, ValidateOnly: request.ValidateOnly,
					ExpectHash: request.ExpectHash, ConfirmEnvironment: request.ConfirmEnvironment})
				var refused *api.Error
				if errors.As(err, &refused) && refused.Status == 404 {
					return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy imports show "+name, "there is no import %q with a number %d (an older server answers the same)", name, to)
				}

				return result, err
			}

			return listThenSave(command, f, send, api.ImportRequest{}, nil, o, plan)
		},
	}
	flags := command.Flags()
	flags.Uint64Var(&to, "to", 0, "The number to go back to")
	flags.BoolVar(&o.diff, "diff", false, "Show all changed lines, not only the first of each")
	flags.BoolVar(&o.plan, "plan", false, "After saving, show what the changed assignments would do to their servers")

	return command
}
