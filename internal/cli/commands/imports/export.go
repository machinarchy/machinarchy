package imports

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// NewExportCommand writes the file of an import from what the server has now.
func NewExportCommand(f *cli.Factory) *cobra.Command {
	var dir string
	var force bool
	command := &cobra.Command{
		Use:   "export [NAME]",
		Short: "Write the file of an import from what the server has now",
		Long: "Writes a file for  machinarchy import  from what the server has now, also when somebody changed it by hand.\n" +
			"Without a name it holds everything: hosts, templates, configurations and assignments.\n\n" +
			"It prints the file; put it into one with  > shop.yaml . With --dir it writes a folder, and the texts of your configurations are normal files in it.\n\n" +
			"No secret and no key stands in it. What the file cannot say is named, with the reason.",
		Example:           "  machinarchy export shop\n  machinarchy export shop --dir shop\n  machinarchy export --dir everything",
		Args:              cobra.MaximumNArgs(1),
		ValidArgsFunction: completeImportNames(f),
		RunE: func(command *cobra.Command, args []string) error {
			if force && dir == "" {
				return clierr.Usagef("--force replaces files in a folder: give --dir too")
			}

			return runExport(command, f, strings.Join(args, ""), dir, force)
		},
	}
	command.Flags().StringVar(&dir, "dir", "", "Write a folder, with the texts of configurations as normal files")
	command.Flags().BoolVar(&force, "force", false, "With --dir: replace files that differ")
	if err := command.MarkFlagDirname("dir"); err != nil {
		panic(err)
	}

	return command
}

func runExport(command *cobra.Command, f *cli.Factory, name, dir string, force bool) error {
	out := command.OutOrStdout()
	printer, err := f.Printer(out, output.FormatTable)
	if err != nil {
		return err
	}
	client, err := newClient(command.Context(), f)
	if err != nil {
		return err
	}
	export, err := client.Export(command.Context(), name, dir != "")
	if err != nil {
		return readError("export", name, err)
	}
	if dir != "" {
		if err := writeFolder(dir, append([]api.NamedFile{export.File}, export.Files...), force); err != nil {
			return err
		}
	}
	quiet := f.Config().Quiet()
	switch {
	case printer.Format() != output.FormatTable:
		return printer.Document(export)
	case dir == "":
		if _, err := io.WriteString(out, export.File.Text); err != nil {
			return err
		}
	case !quiet:
		file := filepath.Join(dir, filepath.FromSlash(export.File.Name))
		if _, err := fmt.Fprintf(out, "Wrote %s%s.\nLook at it: machinarchy import %s --dry-run\n", file, andFiles(len(export.Files)), shared.ShellQuote(file)); err != nil {
			return err
		}
	}
	if quiet {
		return nil
	}

	return writeLeftOut(f.Streams.ErrOut, export)
}

func andFiles(n int) string {
	switch n {
	case 0:
		return ""
	case 1:
		return " and 1 file that it names"
	default:
		return fmt.Sprintf(" and %d files that it names", n)
	}
}

func writeLeftOut(out io.Writer, export *api.ImportExport) error {
	var text strings.Builder
	if len(export.LeftOut) > 0 {
		text.WriteString("\nNot in the file:\n")
	}
	for _, left := range export.LeftOut {
		name := left.Name
		if left.Env != "" {
			name += " (" + left.Env + ")"
		}
		fmt.Fprintf(&text, "  %-10s  %s\n      %s\n", sanitize.Line(left.Kind), sanitize.Line(name), sanitize.Line(left.Why))
	}
	if len(export.Notes) > 0 {
		text.WriteString("\n")
	}
	for _, note := range export.Notes {
		text.WriteString(sanitize.Line(note) + "\n")
	}
	_, err := io.WriteString(out, text.String())

	return err
}

// writeFolder writes the files into dir and nowhere else, whatever names the
// server sends. Files that are there already and differ stay, unless force.
func writeFolder(dir string, files []api.NamedFile, force bool) error {
	for _, file := range files {
		if !plainFileName(file.Name) {
			return clierr.Newf(clierr.ExitFailure, "", "the server names a file %q, which cannot be written into a folder; nothing was written", sanitize.Line(file.Name))
		}
	}
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	var write []api.NamedFile
	var differ []string
	for _, file := range files {
		there, err := root.ReadFile(filepath.FromSlash(file.Name))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			write = append(write, file)
		case err != nil:
			return err
		case string(there) != file.Text:
			write = append(write, file)
			differ = append(differ, file.Name)
		}
	}
	if len(differ) > 0 && !force {
		return clierr.Newf(clierr.ExitFailure, "--force replaces them", "these files are in %s already and differ, so nothing was written: %s", dir, sanitize.Line(strings.Join(differ, ", ")))
	}
	for _, file := range write {
		name := filepath.FromSlash(file.Name)
		if err := root.MkdirAll(filepath.Dir(name), 0o750); err != nil {
			return err
		}
		if err := root.WriteFile(name, []byte(file.Text), 0o600); err != nil {
			return err
		}
	}

	return nil
}

// plainFileName takes a name inside the folder, of which no part starts with a
// dot: Git and shells obey some of those files.
func plainFileName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:") || !filepath.IsLocal(filepath.FromSlash(name)) {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") {
			return false
		}
	}

	return true
}
