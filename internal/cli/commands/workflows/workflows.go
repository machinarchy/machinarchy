package workflows

import (
	"context"
	"encoding/json"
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

// NewWorkflowsCommand manages workflows and their runs (ADR-088).
func NewWorkflowsCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "workflows",
		Short: "Run several steps over hosts, a batch at a time",
		Long: "A workflow is a named list of numbered versions that never change. Each version lists stages of steps: run a\n" +
			"program, run a task, apply a reviewed plan, check health, or wait for an approval. Starting one fixes its\n" +
			"hosts and batches; the server then takes one batch through every step before the next batch starts.",
		Example: "  machinarchy workflows\n  machinarchy workflows create restart-web --file restart-web.yaml\n" +
			"  machinarchy workflows start restart-web --on tier=web --batch-size 2",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return listWorkflows(command, f) },
	}
	command.AddCommand(newWorkflowsShowCommand(f), newWorkflowsVersionsCommand(f), newWorkflowsCreateCommand(f),
		newWorkflowsPublishCommand(f), newWorkflowsStartCommand(f), newWorkflowsRunsCommand(f),
		newWorkflowRunCommand(f, "status", "", "Show a workflow run: batches, stages, steps and hosts", "Changes nothing."),
		newWorkflowRunCommand(f, "pause", "pause", "Start no further step of a workflow run",
			"Steps already started go on. Needs runs:execute."),
		newWorkflowRunCommand(f, "resume", "resume", "Let a paused workflow run go on",
			"The failure count starts again. Needs runs:execute, and the confirmation of protected environments\n(--confirm-env)."),
		newWorkflowRunCommand(f, "abort", "abort", "End a workflow run",
			"Steps already started are not cancelled, and nothing is compensated. Needs runs:execute."),
		newWorkflowRunCommand(f, "approve", "approve", "Approve a workflow run that waits for approval",
			"--step names the approval step the run waits at; leave it out for the approval before the first step. Needs\n"+
				"runs:approve, by someone other than whoever started or last resumed the run."),
		newWorkflowRunCommand(f, "reject", "reject", "Reject a workflow run that waits for approval",
			"The run ends; what it already changed stays. --step as for approve. Needs runs:approve, by someone other than\n"+
				"whoever started or last resumed the run."),
	)

	return command
}

func workflowClient(command *cobra.Command, f *cli.Factory) (api.Client, api.WorkflowClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, nil, err
	}
	workflows, ok := client.(api.WorkflowClient)
	if !ok {
		return nil, nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with workflows")
	}

	return client, workflows, nil
}

// findWorkflow reads one workflow by name or ID.
func findWorkflow(ctx context.Context, client api.WorkflowClient, ref string) (*api.Workflow, error) {
	// Workflow names have the syntax of group names.
	if !target.GroupRef(ref) {
		return nil, clierr.Usagef("%q is not a workflow name or ID", sanitize.Line(ref))
	}
	workflow, err := client.GetWorkflow(ctx, ref)
	if shared.NotFound(err) {
		return nil, clierr.Newf(clierr.ExitNotFound, "machinarchy workflows",
			"no workflow %q (a server older than workflows answers the same)", ref)
	}
	if err != nil {
		return nil, fmt.Errorf("read workflow: %w", err)
	}

	return workflow, nil
}

func listWorkflows(command *cobra.Command, f *cli.Factory) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, client, err := workflowClient(command, f)
	if err != nil {
		return err
	}
	workflows, err := shared.Collect(func(cursor string) (api.Page[api.Workflow], error) {
		return client.ListWorkflows(command.Context(), cursor)
	})
	if shared.NotFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no workflows (it may predate them)")
	}
	if err != nil {
		return fmt.Errorf("list workflows: %w", err)
	}
	slices.SortFunc(workflows, func(a, b api.Workflow) int { return strings.Compare(a.Name, b.Name) })
	if printer.Format() != output.FormatTable {
		return printer.Document(workflows)
	}
	if f.Config().Quiet() {
		names := make([]string, len(workflows))
		for i, workflow := range workflows {
			names[i] = sanitize.Line(workflow.Name)
		}

		return printer.IDs(names)
	}
	if len(workflows) == 0 {
		shared.WriteLine(command.OutOrStdout(), "No workflows yet. Create one with: machinarchy workflows create NAME --file FILE")

		return nil
	}
	rows := make([][]string, len(workflows))
	for i, w := range workflows {
		rows[i] = []string{sanitize.Line(w.Name), fmt.Sprint(w.LatestVersion), shared.LocalTime(w.CreatedAt)}
	}

	return printer.Table([]string{"NAME", "VERSION", "CREATED"}, rows)
}

// workflowView is a workflow with one of its versions.
type workflowView struct {
	api.Workflow `yaml:",inline"`
	Version      *api.WorkflowVersion `json:"version" yaml:"version"`
}

func newWorkflowsShowCommand(f *cli.Factory) *cobra.Command {
	var number uint64
	command := &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a workflow and the document of one version",
		Long:    "Show a workflow and the document of one version.\n\nWithout runs:execute, arguments and task inputs are left out.",
		Example: "  machinarchy workflows show restart-web\n  machinarchy workflows show restart-web --version 2 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, client, err := workflowClient(command, f)
			if err != nil {
				return err
			}
			workflow, err := findWorkflow(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			wanted := number
			if !command.Flags().Changed("version") {
				wanted = workflow.LatestVersion
			}
			version, err := client.GetWorkflowVersion(command.Context(), workflow.ID, wanted)
			if err != nil {
				return fmt.Errorf("read version %d: %w", wanted, err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(workflowView{Workflow: *workflow, Version: version})
			}
			document, err := json.MarshalIndent(version.Document, "", "  ")
			if err != nil {
				return err
			}
			out := command.OutOrStdout()
			row := func(label, value string) { shared.WriteLine(out, fmt.Sprintf("%-11s%s", label, value)) }
			row("Name", sanitize.Line(workflow.Name))
			row("ID", sanitize.Line(workflow.ID))
			row("Version", fmt.Sprintf("%d of %d", version.Number, workflow.LatestVersion))
			if version.SHA256 != "" {
				row("SHA-256", sanitize.Line(version.SHA256))
			}
			row("Published", fmt.Sprintf("%s by %s", shared.LocalTime(version.CreatedAt), shared.NewPeople(command.Context(), f, client).Name(version.CreatedBy)))
			shared.WriteLine(out, sanitize.Text(string(document)))

			return nil
		},
	}
	command.Flags().Uint64Var(&number, "version", 0, "Version number to show (default the latest)")

	return command
}

func newWorkflowsVersionsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "versions NAME",
		Short:   "List the versions of a workflow",
		Example: "  machinarchy workflows versions restart-web",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, client, err := workflowClient(command, f)
			if err != nil {
				return err
			}
			workflow, err := findWorkflow(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			versions, err := shared.Collect(func(cursor string) (api.Page[api.WorkflowVersion], error) {
				return client.ListWorkflowVersions(command.Context(), workflow.ID, cursor)
			})
			if err != nil {
				return fmt.Errorf("list versions: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(versions)
			}
			if f.Config().Quiet() {
				numbers := make([]string, len(versions))
				for i, version := range versions {
					numbers[i] = fmt.Sprint(version.Number)
				}

				return printer.IDs(numbers)
			}
			people := shared.NewPeople(command.Context(), f, client)
			rows := make([][]string, len(versions))
			for i, v := range versions {
				rows[i] = []string{fmt.Sprint(v.Number), shared.LocalTime(v.CreatedAt), people.Name(v.CreatedBy)}
			}

			return printer.Table([]string{"VERSION", "PUBLISHED", "BY"}, rows)
		},
	}
}

// workflowWriteError names the refusal of a server that predates workflows.
func workflowWriteError(action string, err error) error {
	var apiErr *api.Error
	if errors.As(err, &apiErr) && apiErr.Status == 404 {
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no workflows (it may predate them)")
	}

	return fmt.Errorf("%s: %w", action, err)
}

func newWorkflowsCreateCommand(f *cli.Factory) *cobra.Command {
	var file string
	command := &cobra.Command{
		Use:   "create NAME --file FILE",
		Short: "Create a workflow with its first version",
		Long:  "Create a workflow with its first version. Nothing runs. Needs runs:execute.",
		Example: "  machinarchy workflows create restart-web --file restart-web.yaml\n" +
			"  cat restart-web.yaml | machinarchy workflows create restart-web --file -",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q cannot be a workflow name: use a-z, 0-9, '_', '.' and '-'", sanitize.Line(args[0]))
			}
			document, err := shared.ReadDocument(command, file)
			if err != nil {
				return err
			}
			_, client, err := workflowClient(command, f)
			if err != nil {
				return err
			}
			workflow, err := client.CreateWorkflow(command.Context(), args[0], document)
			if err != nil {
				return workflowWriteError("create workflow", err)
			}
			writeCautions(f.Streams.ErrOut, []byte(document), nil)

			return shared.PrintStored(command, f, workflow, fmt.Sprintf("Created workflow %s, version %d. Nothing runs until you start it.",
				sanitize.Line(workflow.Name), workflow.LatestVersion))
		},
	}
	command.Flags().StringVar(&file, "file", "", "YAML or JSON document, or - for standard input")

	return command
}

func newWorkflowsPublishCommand(f *cli.Factory) *cobra.Command {
	var file string
	var expected uint64
	command := &cobra.Command{
		Use:   "publish NAME --file FILE",
		Short: "Publish a new version of a workflow",
		Long: "Adds a version. Runs keep the version they started with.\n" +
			"--expected-version refuses the publish when someone else published since you looked. Needs runs:execute.",
		Example: "  machinarchy workflows publish restart-web --file restart-web.yaml\n" +
			"  machinarchy workflows publish restart-web --file restart-web.yaml --expected-version 3",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			document, err := shared.ReadDocument(command, file)
			if err != nil {
				return err
			}
			_, client, err := workflowClient(command, f)
			if err != nil {
				return err
			}
			workflow, err := findWorkflow(command.Context(), client, args[0])
			if err != nil {
				return err
			}
			latest := workflow.LatestVersion
			if command.Flags().Changed("expected-version") {
				latest = expected
			}
			version, err := client.PublishWorkflowVersion(command.Context(), workflow.ID, latest, document)
			if err != nil {
				return workflowWriteError("publish version", err)
			}
			writeCautions(f.Streams.ErrOut, []byte(document), nil)

			return shared.PrintStored(command, f, version, fmt.Sprintf("Published version %d of %s.", version.Number, sanitize.Line(workflow.Name)))
		},
	}
	command.Flags().StringVar(&file, "file", "", "YAML or JSON document, or - for standard input")
	command.Flags().Uint64Var(&expected, "expected-version", 0, "Latest version you saw (default the latest now)")

	return command
}
