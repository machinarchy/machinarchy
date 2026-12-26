// Package imports has `machinarchy import FILE` and `machinarchy imports`
// (ADR-128). The CLI reads the files, shows the list that the server makes and
// asks. The server decides what is new, what changes and who may do it.
package imports

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/beside"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/fsutil"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

//go:embed example.yaml
var example string

// maxImport is the most that the server takes: the file with the files that it
// names.
const maxImport = 1 << 20

type importOptions struct {
	example       bool
	failOnChanges bool
	diff          bool
	plan          bool
	git           bool
	rev           string
	repository    string
}

// Planner makes the plan of an assignment and shows it, as `assignments plan`
// does.
type Planner func(command *cobra.Command, f *cli.Factory, assignment string) error

// NewImportCommand brings a file in, the first time and every time.
func NewImportCommand(plan Planner) cli.CommandBuilder {
	return func(f *cli.Factory) *cobra.Command {
		var o importOptions
		command := &cobra.Command{
			Use:   "import FILE",
			Short: "Bring in hosts, templates and configurations from one file, or change them",
			Long: "Reads one file with envs, hosts, templates, configs and assignments, shows what is new and what changes, and asks.\n" +
				"What is missing is added, what differs is changed, and the rest is left alone, so the same command serves the\n" +
				"first time and every time. All of it is saved or nothing. What is no longer in the file stays, and is named.\n\n" +
				"No server is changed: what a configuration does to a server is planned and applied as always. Afterwards the\n" +
				"command says what is left to do.\n\n" +
				"The file may name others with  file:  and  contentFile: . They must be in its folder or below it, and only they\n" +
				"are read and sent. Without a file yet, start from  machinarchy import --example.\n\n" +
				"--git reads the file and those that it names from a commit (HEAD, or --git-rev) in place of the folder, and the\n" +
				"import and its configurations record that commit. Only this computer runs git; the server never does.\n\n" +
				"Exit code: 0 done, or nothing to do; 2 the file has mistakes; 7 something changed meanwhile, so nothing was saved;\n" +
				"8 with --fail-on-changes, something would change.",
			Example: "  machinarchy import --example\n  machinarchy import shop.yaml --dry-run\n  machinarchy import shop.yaml\n" +
				"  machinarchy import shop.yaml --plan\n  machinarchy import shop.yaml --yes --confirm-env production\n" +
				"  machinarchy import shop.yaml --dry-run --fail-on-changes\n  machinarchy import shop.yaml --git",
			Args:              cobra.MaximumNArgs(1),
			ValidArgsFunction: shared.CompleteFile,
			Annotations:       map[string]string{cli.AnnotationDryRun: "true"},
			RunE: func(command *cobra.Command, args []string) error {
				switch {
				case o.example && len(args) > 0:
					return clierr.Usagef("--example prints a file and takes none")
				case o.example:
					_, err := io.WriteString(command.OutOrStdout(), example)

					return err
				case len(args) == 0:
					return clierr.Newf(clierr.ExitUsage, "machinarchy import --example > shop.yaml", "say which file: machinarchy import FILE")
				case o.failOnChanges && !f.DryRun():
					return clierr.Usagef("--fail-on-changes only looks: give --dry-run too")
				case o.plan && f.DryRun():
					return errPlanOrDryRun
				case !o.git && (command.Flags().Changed("git-rev") || command.Flags().Changed("git-repository")):
					return clierr.Usagef("--git-rev and --git-repository need --git")
				case o.git && args[0] == "-":
					return clierr.Usagef("--git reads a file of the repository, not standard input")
				}

				return runImport(command, f, args[0], o, plan)
			},
		}
		flags := command.Flags()
		flags.BoolVar(&o.example, "example", false, "Print a small file with comments to start from")
		flags.BoolVar(&o.failOnChanges, "fail-on-changes", false, "With --dry-run, exit with 8 when something would change")
		flags.BoolVar(&o.diff, "diff", false, "Show all changed lines, not only the first of each")
		flags.BoolVar(&o.plan, "plan", false, "After saving, show what the changed assignments would do to their servers")
		flags.BoolVar(&o.git, "git", false, "Read the files from a Git commit, not from the folder, and record the commit")
		flags.StringVar(&o.rev, "git-rev", "HEAD", "Commit to read with --git")
		flags.StringVar(&o.repository, "git-repository", "", "Repository to record with --git (default the origin remote)")

		return command
	}
}

var errPlanOrDryRun = clierr.Usagef("--plan makes plans of what was saved, and --dry-run saves nothing: give one of them")

func runImport(command *cobra.Command, f *cli.Factory, file string, o importOptions, plan Planner) error {
	request, problems, err := readImport(command, file, o)
	if err != nil {
		return err
	}
	client, err := importClient(command.Context(), f, request)
	if err != nil {
		return err
	}

	return listThenSave(command, f, client.Import, request, problems, o, plan)
}

// sender asks the server for a list, or to save what the list says.
type sender func(ctx context.Context, request api.ImportRequest) (*api.ImportResult, error)

// listThenSave shows what would change, asks and saves.
func listThenSave(command *cobra.Command, f *cli.Factory, send sender, request api.ImportRequest, problems []beside.Problem, o importOptions, plan Planner) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	quiet, document := f.Config().Quiet(), printer.Format() != output.FormatTable
	request.ValidateOnly = true
	list, err := send(command.Context(), request)
	if err != nil || len(problems) > 0 {
		return refusal(f, problems, err)
	}

	out := f.Streams.ErrOut
	if f.DryRun() && !document {
		out = command.OutOrStdout()
	}
	if quiet {
		out = io.Discard
	}
	writeList(out, list, o.diff)
	switch {
	case f.DryRun():
		return afterDryRun(printer, f, list, o, document && !quiet)
	case !list.Changes:
		writeTodo(out, list)
		if document {
			return printer.Document(list)
		}

		return nil
	}

	if request.ConfirmEnvironment, err = confirm(f, list); err != nil {
		return err
	}
	request.ValidateOnly, request.ExpectHash = false, list.Hash
	saved, err := send(command.Context(), request)
	if err != nil {
		return saveError(command.Context(), f, send, request, o.diff, err)
	}

	return afterSave(command, f, printer, saved, out, plan, o)
}

func afterDryRun(printer *output.Printer, f *cli.Factory, list *api.ImportResult, o importOptions, document bool) error {
	if document {
		if err := printer.Document(list); err != nil {
			return err
		}
	} else if !f.Config().Quiet() {
		shared.WriteLine(f.Streams.ErrOut, "Dry run: nothing was saved.")
	}
	if o.failOnChanges && list.Changes {
		return clierr.Reported(clierr.ExitPartial)
	}

	return nil
}

func afterSave(command *cobra.Command, f *cli.Factory, printer *output.Printer, saved *api.ImportResult, out io.Writer, plan Planner, o importOptions) error {
	switch {
	case printer.Format() != output.FormatTable:
		if err := printer.Document(saved); err != nil {
			return err
		}
	case f.Config().Quiet():
		shared.WriteLine(command.OutOrStdout(), fmt.Sprint(saved.Number)) // what a rollback takes
	default:
		shared.WriteLine(command.OutOrStdout(), fmt.Sprintf("Saved %s, number %d.", sanitize.Line(saved.Name), saved.Number))
	}
	writeTodo(out, saved)
	if !o.plan {
		return nil
	}
	names := todo(saved, "plan")
	if len(names) == 0 {
		shared.WriteLine(out, "No plan to make: no assignment that waits for an apply was changed.")
	}
	var failed error
	for _, name := range names {
		shared.WriteLine(out, "\nPlan of "+sanitize.Line(name)+":")
		if err := plan(command, f, name); err != nil {
			if !clierr.IsReported(err) {
				shared.WriteLine(f.Streams.ErrOut, "  "+sanitize.Line(err.Error()))
			}
			failed = err
		}
	}
	if failed != nil {
		return clierr.Reported(clierr.ExitCode(failed)) // each plan has said why
	}

	return nil
}

// confirm asks: for the name of each protected environment once, and yes or no
// when no name was typed. It returns the environments that were confirmed.
func confirm(f *cli.Factory, list *api.ImportResult) ([]string, error) {
	protected := slices.Clone(list.ConfirmEnvironment)
	// This computer may guard an environment that the server does not.
	for _, line := range list.Lines {
		env := line.Env
		if line.Kind == "env" {
			env = line.Name
		}
		if (line.Action == "new" || line.Action == "changed") && env != "" && !slices.Contains(protected, env) && f.Config().LocalProtected(env) {
			protected = append(protected, env)
		}
	}
	if err := shared.ConfirmRun(f, &shared.RunRequest{}, &api.TargetSet{}, protected, "Save?"); err != nil {
		return nil, err
	}

	return protected, nil
}

// saveError explains a save that was refused. When something changed since the
// list was made, it shows how it is now.
func saveError(ctx context.Context, f *cli.Factory, send sender, request api.ImportRequest, all bool, err error) error {
	var refused *api.Error
	if !errors.As(err, &refused) || refused.Status != 409 || refused.Field("code") != "conflict" {
		return refusal(f, nil, err)
	}
	shared.WriteLine(f.Streams.ErrOut, "\nSomething changed since the list was made, so nothing was saved. This is the list now:\n")
	request.ValidateOnly, request.ExpectHash = true, ""
	list, listErr := send(ctx, request)
	if listErr != nil {
		return refusal(f, nil, listErr)
	}
	writeList(f.Streams.ErrOut, list, all)

	return clierr.Newf(clierr.ExitConflict, "run the command again", "nothing was saved: something changed meanwhile")
}

// importClient is the client for the import. Some lines can only come from a
// signed-in owner, so the saved login session is used for them when there is
// one, unless MACHINARCHY_TOKEN names a credential.
func importClient(ctx context.Context, f *cli.Factory, request api.ImportRequest) (api.ImportClient, error) {
	if needsOwner(request) {
		return ownerImportClient(ctx, f)
	}

	return newClient(ctx, f)
}

func ownerImportClient(ctx context.Context, f *cli.Factory) (api.ImportClient, error) {
	if os.Getenv("MACHINARCHY_TOKEN") == "" {
		if _, err := f.OwnerClient(); err == nil {
			f.RequireOwner()
		}
	}

	return newClient(ctx, f)
}

func newClient(ctx context.Context, f *cli.Factory) (api.ImportClient, error) {
	client, err := f.NewAPIClient(ctx)
	if err != nil {
		return nil, err
	}
	imports, ok := client.(api.ImportClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with imports")
	}

	return imports, nil
}

// needsOwner looks for words that only an owner may use. The server decides.
func needsOwner(request api.ImportRequest) bool {
	for _, file := range append([]api.NamedFile{request.File}, request.Files...) {
		for _, word := range []string{"access", "hostKey", "contentFrom"} {
			if strings.Contains(file.Text, word) {
				return true
			}
		}
	}

	return false
}

// readImport reads the import with the files that it names. Named files that
// cannot be sent are problems, to be shown with what the server finds.
func readImport(command *cobra.Command, file string, o importOptions) (request api.ImportRequest, problems []beside.Problem, err error) {
	var folder beside.Folder
	main := beside.File{Name: "standard input"}
	switch {
	case o.git:
		commit, err := beside.OpenCommit(command.Context(), filepath.Dir(fsutil.ArgPath(file)), o.rev)
		if err != nil {
			return request, nil, clierr.Usagef("--git: %v", err)
		}
		folder, main.Name = commit, filepath.Base(fsutil.ArgPath(file))
		if main.Text, err = commit.Read(main.Name, maxImport); err != nil {
			return request, nil, gitReadError(err)
		}
		source, err := commit.Source(o.repository, main.Name)
		if err != nil {
			return request, nil, clierr.Usagef("--git: %v", err)
		}
		request.Source = &api.ConfigSource{Repository: source.Repository, Commit: source.Commit, Path: source.Path}
	case file == "-":
		if main.Text, err = readAll(shared.Input(command.InOrStdin()), file); err != nil {
			return request, nil, err
		}
	default:
		path := fsutil.ArgPath(file)
		// #nosec G304 -- the person names the file to import.
		opened, err := os.Open(path)
		if err != nil {
			return request, nil, clierr.Usage(err)
		}
		defer func() { _ = opened.Close() }() // read-only: a close error cannot lose data
		if main.Text, err = readAll(opened, file); err != nil {
			return request, nil, err
		}
		if folder, err = beside.Open(filepath.Dir(path)); err != nil {
			return request, nil, clierr.Usage(err)
		}
		defer func() { _ = folder.Close() }()
		main.Name = filepath.Base(path)
	}
	files, problems := beside.Import(main, folder)
	request.File = api.NamedFile(main)
	total := len(main.Text)
	for _, one := range files {
		request.Files = append(request.Files, api.NamedFile(one))
		total += len(one.Text)
	}
	if total > maxImport {
		return request, nil, tooLarge()
	}

	return request, problems, nil
}

func gitReadError(err error) error {
	var large *beside.SizeError
	if errors.As(err, &large) {
		return tooLarge()
	}

	return clierr.Usagef("--git: %v", err)
}

func tooLarge() error {
	return clierr.Newf(clierr.ExitUsage, "split it, each part with its own name", "the file and the files that it names are together larger than 1 MiB")
}

func readAll(reader io.Reader, file string) (string, error) {
	text, err := io.ReadAll(io.LimitReader(reader, maxImport+1))
	switch {
	case err != nil:
		return "", clierr.Usagef("cannot read %s: %s", sanitize.Line(file), sanitize.Line(err.Error()))
	case len(text) > maxImport:
		return "", tooLarge()
	}

	return string(text), nil
}
