package imports

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// NewImportsCommand lists what was imported, shows one import, goes back to an
// earlier number and takes an import back.
func NewImportsCommand(plan Planner) cli.CommandBuilder {
	return func(f *cli.Factory) *cobra.Command { return newImportsCommand(f, plan) }
}

func newImportsCommand(f *cli.Factory, plan Planner) *cobra.Command {
	command := &cobra.Command{
		Use:   "imports",
		Short: "List what was imported, and when",
		Long: "An import has the name that stands in its file, and a number that goes up by one with every save. The server\n" +
			"remembers what belongs to it. A file is brought in with  machinarchy import FILE.",
		Example: "  machinarchy imports\n  machinarchy imports show shop\n  machinarchy imports rollback shop --to 3\n  machinarchy imports remove shop",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			client, err := newClient(command.Context(), f)
			if err != nil {
				return err
			}
			imports, err := allImports(command.Context(), client)
			if err != nil {
				return readError("list imports", "", err)
			}
			people := shared.NewPeople(command.Context(), f, client)
			names, rows := make([]string, len(imports)), make([][]string, len(imports))
			table := !f.Config().Quiet() && printsTable(f, command)
			for i, one := range imports {
				names[i] = one.Name
				if table {
					rows[i] = []string{sanitize.Line(one.Name), fmt.Sprint(one.Latest.Number), shared.LocalTime(one.Latest.CreatedAt), people.Actor(one.Latest.CreatedBy)}
				}
			}

			return shared.PrintList(command, f, imports, names, []string{"NAME", "NUMBER", "WHEN", "BY"}, rows)
		},
	}
	command.AddCommand(newImportsShowCommand(f), newImportsRollbackCommand(f, plan), newImportsRemoveCommand(f))
	shared.CompleteChildren(command, completeImportNames(f), "show", "rollback", "remove")

	return command
}

func printsTable(f *cli.Factory, command *cobra.Command) bool {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)

	return err == nil && printer.Format() == output.FormatTable
}

func newImportsShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show the numbers of an import and what belongs to it",
		Example: "  machinarchy imports show shop",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not the name of an import", sanitize.Line(args[0]))
			}
			ctx := command.Context()
			client, err := newClient(ctx, f)
			if err != nil {
				return err
			}
			detail, err := client.GetImport(ctx, args[0])
			if err != nil {
				return readError("read import", args[0], err)
			}
			numbers, err := shared.Collect(func(cursor string) (api.Page[api.ImportNumber], error) {
				return client.ListImportNumbers(ctx, detail.ID, cursor)
			})
			if err != nil {
				return readError("read the numbers of the import", args[0], err)
			}

			return showImport(command, f, client, detail, numbers)
		},
	}
}

func showImport(command *cobra.Command, f *cli.Factory, client api.ImportClient, detail *api.ImportDetail, numbers []api.ImportNumber) error {
	out := command.OutOrStdout()
	printer, err := f.Printer(out, output.FormatTable)
	if err != nil {
		return err
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(struct {
			api.ImportDetail `yaml:",inline"`
			Numbers          []api.ImportNumber `json:"numbers" yaml:"numbers"`
		}{*detail, numbers})
	}
	if f.Config().Quiet() {
		shared.WriteLine(out, detail.ID)

		return nil
	}
	people := shared.NewPeople(command.Context(), f, client)
	rows := make([][]string, len(numbers))
	for i, one := range numbers {
		commit := "-"
		if one.Source != nil {
			commit = sanitize.Line(fmt.Sprintf("%.12s", one.Source.Commit))
		}
		rows[i] = []string{fmt.Sprint(one.Number), shared.LocalTime(one.CreatedAt), people.Actor(one.CreatedBy), fmt.Sprint(one.New), fmt.Sprint(one.Changed), commit}
	}
	if err := printer.Table([]string{"NUMBER", "WHEN", "BY", "NEW", "CHANGED", "COMMIT"}, rows); err != nil {
		return err
	}
	shared.WriteLine(out, "")
	if len(detail.Things) == 0 {
		shared.WriteLine(out, "Nothing belongs to it now.")

		return nil
	}
	things := make([][]string, len(detail.Things))
	for i, one := range detail.Things {
		before := "no"
		if one.Existed {
			before = "yes"
		}
		things[i] = []string{sanitize.Line(one.Kind), sanitize.Line(one.Name), shared.OrDash(sanitize.Line(one.Env)), before}
	}

	return printer.Table([]string{"KIND", "NAME", "ENV", "THERE BEFORE"}, things)
}

func allImports(ctx context.Context, client api.ImportClient) ([]api.Import, error) {
	imports, err := shared.Collect(func(cursor string) (api.Page[api.Import], error) { return client.ListImports(ctx, cursor) })
	if err != nil {
		return nil, err
	}
	slices.SortFunc(imports, func(a, b api.Import) int { return strings.Compare(a.Name, b.Name) })

	return imports, nil
}

// readError names the two reasons for a 404: no such import, or an old server.
func readError(action, name string, err error) error {
	var apiErr *api.Error
	switch {
	case !errors.As(err, &apiErr) || apiErr.Status != 404:
		return fmt.Errorf("%s: %w", action, err)
	case name == "":
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no imports (it may predate them)")
	default:
		return clierr.Newf(clierr.ExitNotFound, "machinarchy imports", "no import %q (a server older than imports answers the same)", sanitize.Line(name))
	}
}

func completeImportNames(f *cli.Factory) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, _ string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if imports, ok := client.(api.ImportClient); ok {
			if all, err := allImports(ctx, imports); err == nil {
				for _, one := range all {
					names = append(names, one.Name)
				}
			}
		}

		return names, cobra.ShellCompDirectiveNoFileComp
	})
}
