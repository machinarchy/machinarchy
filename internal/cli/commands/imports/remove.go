package imports

import (
	"context"
	"errors"
	"fmt"
	"io"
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

func newImportsRemoveCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "remove NAME",
		Short: "Take a whole import back",
		Long: "Removes from Machinarchy what the import brought, and the import with its numbers and files. What was there before\n" +
			"the import stays, and so does what something else uses. The list says what goes, what stays and why.\n\n" +
			"You confirm by typing the name of the import (in a script: --confirm NAME); --yes is not enough. All of it goes or\n" +
			"nothing. No server is changed: files and programs stay on it.",
		Example:     "  machinarchy imports remove shop --dry-run\n  machinarchy imports remove shop\n  machinarchy imports remove shop --confirm shop",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not the name of an import", sanitize.Line(args[0]))
			}
			client, err := newClient(command.Context(), f)
			if err != nil {
				return err
			}

			return removeImport(command, f, client, args[0])
		},
	}
}

func removeImport(command *cobra.Command, f *cli.Factory, client api.ImportClient, name string) error {
	ctx := command.Context()
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	quiet, document := f.Config().Quiet(), printer.Format() != output.FormatTable
	list, err := client.RemoveImport(ctx, name, api.ImportRemovalRequest{ValidateOnly: true})
	if err != nil {
		return removeError(name, err)
	}
	out := f.Streams.ErrOut
	if f.DryRun() && !document {
		out = command.OutOrStdout()
	}
	if quiet {
		out = io.Discard
	}
	writeRemoval(out, list)
	if f.DryRun() {
		if document {
			return printer.Document(list)
		}
		if !quiet {
			shared.WriteLine(f.Streams.ErrOut, "Dry run: nothing was removed.")
		}

		return nil
	}

	protected := protectedOf(f, list)
	for _, env := range protected {
		if err := shared.ConfirmProtectedEnv(f, env, true); err != nil {
			return err
		}
	}
	if err := f.ConfirmTyped(fmt.Sprintf("Remove the import %q?", sanitize.Line(list.Name)), list.Name); err != nil {
		return err
	}
	removed, err := client.RemoveImport(ctx, name, api.ImportRemovalRequest{ExpectHash: list.Hash, ConfirmEnvironment: protected})
	if err != nil {
		return removeChanged(ctx, f, client, name, err)
	}
	if document {
		return printer.Document(removed)
	}
	if quiet {
		return nil
	}
	went := 0
	for _, line := range removed.Lines {
		if line.Action == "goes" {
			went++
		}
	}
	shared.WriteLine(command.OutOrStdout(), fmt.Sprintf("Removed %s: %s went, %d stayed.", sanitize.Line(removed.Name), shared.Plural(went, "thing"), len(removed.Lines)-went))

	return nil
}

// protectedOf are the environments whose name is asked for. This computer may
// guard one that the server does not.
func protectedOf(f *cli.Factory, list *api.ImportRemoval) []string {
	protected := slices.Clone(list.ConfirmEnvironment)
	for _, line := range list.Lines {
		env := line.Env
		if line.Kind == "env" {
			env = line.Name
		}
		if line.Action == "goes" && env != "" && !slices.Contains(protected, env) && f.Config().LocalProtected(env) {
			protected = append(protected, env)
		}
	}

	return protected
}

func writeRemoval(out io.Writer, list *api.ImportRemoval) {
	shared.WriteLine(out, fmt.Sprintf("Import %s\n", sanitize.Line(list.Name)))
	names := make([]string, len(list.Lines))
	width := 0
	for i, one := range list.Lines {
		names[i] = sanitize.Line(one.Name)
		if one.Env != "" {
			names[i] = sanitize.Line(one.Env) + "/" + names[i]
		}
		width = max(width, len(names[i]))
	}
	for i, one := range list.Lines {
		why := sanitize.Line(one.Why)
		if command := removeCommand(one.Kind, one.Name, one.Env); one.Action != "goes" && command != "" {
			why += ": " + command
		}
		shared.WriteLine(out, strings.TrimRight(fmt.Sprintf("  %-5s  %-10s  %-*s  %s", sanitize.Line(one.Action), sanitize.Line(one.Kind), width, names[i], why), " "))
	}
	if len(list.Lines) == 0 {
		shared.WriteLine(out, "  Nothing belongs to it now. Only the import itself goes.")
	}
	shared.WriteLine(out, "\nThe numbers and files of the import go too. No server is changed: files and programs stay on it.")
}

func removeError(name string, err error) error {
	var refused *api.Error
	if errors.As(err, &refused) && refused.Status == 404 {
		return clierr.Newf(clierr.ExitNotFound, "machinarchy imports", "there is no import %q (an older server answers the same)", sanitize.Line(name))
	}

	return fmt.Errorf("remove import: %w", err)
}

// removeChanged explains a refused removal. When something changed since the
// list was made, it shows how it is now.
func removeChanged(ctx context.Context, f *cli.Factory, client api.ImportClient, name string, err error) error {
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Status != 409 || refused.Field("code") != "conflict" {
		return removeError(name, err)
	}
	list, listErr := client.RemoveImport(ctx, name, api.ImportRemovalRequest{ValidateOnly: true})
	if listErr != nil {
		return removeError(name, listErr)
	}
	shared.WriteLine(f.Streams.ErrOut, "\nSomething changed since the list was made, so nothing was removed. This is the list now:\n")
	writeRemoval(f.Streams.ErrOut, list)

	return clierr.Newf(clierr.ExitConflict, "run the command again", "nothing was removed: something changed meanwhile")
}
