package templates

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"go.yaml.in/yaml/v3"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// NewTemplatesCommand manages run templates (ADR-106).
func NewTemplatesCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "templates",
		Short: "Save a run with a name and run it again",
		Long: "A run template is a program, its arguments and a default target, saved on the server as numbered revisions\n" +
			"that never change. Arguments are fixed text or parameters you give when you run it, with\n" +
			"`machinarchy run --template NAME --param KEY=VALUE`. A template allows nothing by itself: the server's\n" +
			"execution setting, approval rules and protected environments apply to every run.",
		Example: "  machinarchy templates\n  machinarchy templates create restart --file restart.yaml\n" +
			"  machinarchy templates create restart --from-run r-4k2p9x1a\n" +
			"  machinarchy run --template restart --param unit=nginx --on tier=web",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return listTemplates(command, f) },
	}
	command.AddCommand(newShowCommand(f), newCreateCommand(f), newPublishCommand(f), newDeleteCommand(f))

	return command
}

func templateClient(command *cobra.Command, f *cli.Factory) (api.RunTemplateClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}

	return shared.RunTemplates(client)
}

func listTemplates(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, err := templateClient(command, f)
	if err != nil {
		return err
	}
	templates, err := shared.Collect(func(cursor string) (api.Page[api.RunTemplate], error) {
		return client.ListRunTemplates(command.Context(), cursor)
	})
	if shared.NotFound(err) {
		return noTemplates()
	}
	if err != nil {
		return fmt.Errorf("list templates: %w", err)
	}
	slices.SortFunc(templates, func(a, b api.RunTemplate) int { return strings.Compare(a.Name, b.Name) })
	if printer.Format() != output.FormatTable {
		return printer.Document(templates)
	}
	if f.Config().Quiet() {
		names := make([]string, len(templates))
		for i, template := range templates {
			names[i] = sanitize.Line(template.Name)
		}

		return printer.IDs(names)
	}
	if len(templates) == 0 {
		shared.WriteLine(command.OutOrStdout(), "No templates yet. Create one with: machinarchy templates create NAME --file FILE")

		return nil
	}
	rows := make([][]string, len(templates))
	for i, template := range templates {
		rows[i] = []string{sanitize.Line(template.Name), fmt.Sprint(template.LatestRevision), sanitize.Line(template.Description)}
	}

	return printer.Table([]string{"NAME", "REVISION", "DESCRIPTION"}, rows)
}

func noTemplates() error {
	return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no run templates (it may predate them)")
}

// templateView is a template with one of its revisions.
type templateView struct {
	api.RunTemplate `yaml:",inline"`
	Revision        *api.RunTemplateRevision `json:"revision" yaml:"revision"`
}

func newShowCommand(f *cli.Factory) *cobra.Command {
	var number uint64
	command := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show the program, arguments and target of a template",
		Long:    "Show the program, arguments and default target of one revision. Needs runs:execute.",
		Example: "  machinarchy templates show restart\n  machinarchy templates show restart --revision 2 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := templateClient(command, f)
			if err != nil {
				return err
			}
			template, revision, err := shared.ReadRunTemplate(command.Context(), client, args[0], number)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(templateView{RunTemplate: *template, Revision: revision})
			}
			spec, err := yaml.Marshal(revision.Spec)
			if err != nil {
				return err
			}
			out := command.OutOrStdout()
			row := func(label, value string) { shared.WriteLine(out, fmt.Sprintf("%-11s%s", label, value)) }
			row("Name", sanitize.Line(template.Name))
			row("ID", sanitize.Line(template.ID))
			row("Revision", fmt.Sprintf("%d of %d", revision.Number, template.LatestRevision))
			row("Published", fmt.Sprintf("%s by %s", shared.LocalTime(revision.CreatedAt), shared.NewPeople(command.Context(), f, client).Name(revision.CreatedBy)))
			shared.WriteLine(out, sanitize.Text(strings.TrimRight(string(spec), "\n")))

			return nil
		},
	}
	command.Flags().Uint64Var(&number, "revision", 0, "Revision to show (default the latest)")

	return command
}

// readSpec reads a template file, YAML or JSON. An unknown key is refused, so
// that a misspelt one is not silently dropped.
func readSpec(command *cobra.Command, file string) (api.RunTemplateSpec, error) {
	var spec api.RunTemplateSpec
	document, err := shared.ReadDocument(command, file)
	if err != nil {
		return spec, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader([]byte(document)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&spec); err != nil {
		return spec, clierr.Usagef("the template file is not valid: %s", sanitize.Line(err.Error()))
	}

	return spec, nil
}

// writeError names the refusal of a server that predates run templates, or a
// field of spec: such a server says only that the request is invalid.
func writeError(action string, spec api.RunTemplateSpec, err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return noTemplates()
	}
	limited := slices.ContainsFunc(spec.Args, func(arg api.RunTemplateArg) bool { return arg.Param != nil && arg.Param.Allowed != nil })
	if limited && apiErr != nil && apiErr.Status == http.StatusBadRequest && apiErr.Message == "invalid request" {
		return clierr.Newf(clierr.ExitFailure, "upgrade the server, or leave out allowed",
			"the server refused the template and nothing was stored; it may predate allowed values")
	}

	return fmt.Errorf("%s: %w", action, err)
}

const fileHelp = "YAML or JSON file, or - for standard input"

func newCreateCommand(f *cli.Factory) *cobra.Command {
	var file, fromRun string
	var withHosts bool
	command := &cobra.Command{
		Use:   "create NAME --file FILE | --from-run ID",
		Short: "Create a template with its first revision",
		Long: "Create a template with its first revision. Nothing runs. Needs runs:execute.\n\n" +
			"The file holds program, args (each a value or a param with name, type and default), and optionally\n" +
			"description, targets, timeoutSeconds, concurrency and retry. Parameter types are unit, word, int, path\n" +
			"and any. A param with allowed, for example allowed: [test, live], takes only these values. Do not put\n" +
			"secrets in it.\n\n" +
			"--from-run saves the program of a run instead, with its time limit, hosts at once and retry. Every argument\n" +
			"becomes fixed text, saved as it is: do not save a run whose arguments hold a secret. It shows the template and\n" +
			"asks; --yes skips the question. The hosts of the run are saved as the default target only with --with-hosts.",
		Example: "  machinarchy templates create restart --file restart.yaml\n" +
			"  machinarchy templates create restart --from-run r-4k2p9x1a",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q cannot be a template name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(args[0]))
			}
			var spec api.RunTemplateSpec
			var err error
			switch run := command.Flags().Changed("from-run"); {
			case run && command.Flags().Changed("file"):
				err = clierr.Usagef("give --file or --from-run, not both")
			case run:
				spec, err = specFromRun(command, f, args[0], fromRun, withHosts)
			case withHosts:
				err = clierr.Usagef("--with-hosts goes with --from-run; in a file, write targets")
			default:
				spec, err = readSpec(command, file)
			}
			if err != nil {
				return err
			}
			client, err := templateClient(command, f)
			if err != nil {
				return err
			}
			template, err := client.CreateRunTemplate(command.Context(), args[0], spec)
			if err != nil {
				return writeError("create template", spec, err)
			}

			return shared.PrintStored(command, f, template, fmt.Sprintf("Created template %s, revision %d. Nothing runs until you run it.",
				sanitize.Line(template.Name), template.LatestRevision))
		},
	}
	command.Flags().StringVar(&file, "file", "", fileHelp)
	command.Flags().StringVar(&fromRun, "from-run", "", "Save the program of this run, for example r-4k2p9x1a")
	command.Flags().BoolVar(&withHosts, "with-hosts", false, "With --from-run: save the run's hosts as the default target")

	return command
}

func newPublishCommand(f *cli.Factory) *cobra.Command {
	var file string
	var expected uint64
	command := &cobra.Command{
		Use:   "publish NAME --file FILE",
		Short: "Publish a new revision of a template",
		Long: "Adds a revision; earlier ones are unchanged.\n" +
			"--expected-revision refuses the publish when someone else published since you looked. Needs runs:execute.",
		Example: "  machinarchy templates publish restart --file restart.yaml\n" +
			"  machinarchy templates publish restart --file restart.yaml --expected-revision 3",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			spec, err := readSpec(command, file)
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
			latest := template.LatestRevision
			if command.Flags().Changed("expected-revision") {
				latest = expected
			}
			revision, err := client.PublishRunTemplateRevision(command.Context(), template.ID, latest, spec)
			if err != nil {
				return writeError("publish revision", spec, err)
			}

			return shared.PrintStored(command, f, revision, fmt.Sprintf("Published revision %d of %s.", revision.Number, sanitize.Line(template.Name)))
		},
	}
	command.Flags().StringVar(&file, "file", "", fileHelp)
	command.Flags().Uint64Var(&expected, "expected-revision", 0, "Latest revision you saw (default the latest now)")

	return command
}

func newDeleteCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "delete NAME",
		Short: "Delete a template and its revisions",
		Long: "Stops new runs from the template. Past runs keep the name and revision they recorded. Needs runs:execute.\n" +
			"Asks first; --yes skips the question.",
		Example: "  machinarchy templates delete restart",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			client, err := templateClient(command, f)
			if err != nil {
				return err
			}
			template, err := shared.FindRunTemplate(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			if err := f.RequireConfirmation(fmt.Sprintf("Delete template %s?", sanitize.Line(template.Name))); err != nil {
				return err
			}
			if err := client.DeleteRunTemplate(command.Context(), template.ID); err != nil {
				return writeError("delete template", api.RunTemplateSpec{}, err)
			}
			shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Deleted template %s.", sanitize.Line(template.Name)))

			return nil
		},
	}
}
