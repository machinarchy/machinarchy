package workflows

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

const (
	workflowPendingApproval = "pending_approval"
	workflowPaused          = "paused"
	workflowHostPending     = "pending"
	workflowHostFailed      = "failed"
)

type workflowStartFlags struct {
	on, except string
	groups     []string
	plans      []string
	settings   api.WorkflowRunSettings
}

func newWorkflowsStartCommand(f *cli.Factory) *cobra.Command {
	var o workflowStartFlags
	command := &cobra.Command{
		Use:   "start NAME (--on TARGET | --group NAME) --batch-size N",
		Short: "Start a run of a workflow on hosts",
		Long: "Shows the hosts and asks. The run takes --batch-size hosts through every step, then the next batch, and\n" +
			"pauses when --failure-threshold hosts (default 1) have failed. It ends 24 hours after it started.\n\n" +
			"A workflow with apply or health_check steps needs --plan once for each assignment those steps name: a plan\n" +
			"you reviewed, made with `assignments plan`.\n\n" +
			"The command starts the run and returns; follow it with `workflows status`. Needs runs:execute.\n" +
			"Exit code 10: the run waits for approval.\n\n" +
			"The CLI never starts a run twice by itself. When no answer came it shows the --idempotency-key it sent, or use\n" +
			"your own: the same command with the same key returns the run already created, if the server honors keys.",
		Example: "  machinarchy workflows start restart-web --on tier=web --batch-size 2\n" +
			"  machinarchy workflows start upgrade-web --group web --batch-size 5 --failure-threshold 2 --plan 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			switch {
			case o.on == "" && len(o.groups) == 0:
				return clierr.Usagef("say which hosts with --on or --group")
			case o.settings.BatchSize < 1:
				return clierr.Usagef("--batch-size is required and is at least 1")
			case command.Flags().Changed("failure-threshold") && o.settings.FailureThreshold < 1:
				return clierr.Usagef("--failure-threshold is at least 1")
			}
			if err := shared.CheckIdempotencyKey(command, o.settings.IdempotencyKey); err != nil {
				return err
			}
			for _, plan := range o.plans {
				if !target.GroupRef(plan) {
					return clierr.Usagef("%q is not a plan ID", sanitize.Line(plan))
				}
			}

			return runWorkflowStart(command, f, args[0], o)
		},
	}
	flags := command.Flags()
	flags.StringVar(&o.on, "on", "", "Hosts: a name, a tag such as tier=web, or all")
	flags.StringVar(&o.except, "except", "", "Hosts to leave out")
	flags.StringSliceVar(&o.groups, "group", nil, "Host group (repeatable)")
	flags.IntVar(&o.settings.BatchSize, "batch-size", 0, "Take this many hosts through the steps at a time")
	flags.IntVar(&o.settings.FailureThreshold, "failure-threshold", 0, "Pause the run when this many hosts failed (default 1)")
	flags.Uint64Var(&o.settings.Version, "version", 0, "Version to run (default the latest)")
	flags.StringVar(&o.settings.IdempotencyKey, "idempotency-key", "", "Name this start so that sending it again returns the same run")
	flags.StringSliceVar(&o.plans, "plan", nil, "ID of a reviewed plan for an apply or health_check step (repeatable)")

	return command
}

func runWorkflowStart(command *cobra.Command, f *cli.Factory, ref string, o workflowStartFlags) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, workflows, err := workflowClient(command, f)
	if err != nil {
		return err
	}
	ctx := command.Context()
	workflow, err := findWorkflow(ctx, workflows, ref)
	if err != nil {
		return err
	}
	settings := o.settings
	if settings.Version == 0 {
		// The version shown is the one that runs, also if another is published
		// while the person decides.
		settings.Version = workflow.LatestVersion
	}
	if len(o.plans) > 0 {
		_, configurations, err := shared.ConfigurationClient(command, f)
		if err != nil {
			return err
		}
		for _, id := range o.plans {
			plan, err := configurations.GetConfigPlan(ctx, id)
			if shared.NotFound(err) {
				return clierr.Newf(clierr.ExitNotFound, "request one with: machinarchy assignments plan NAME", "no plan %q", sanitize.Line(id))
			}
			if err != nil {
				return fmt.Errorf("read plan: %w", err)
			}
			if plan.Hash == "" {
				return clierr.Newf(clierr.ExitConflict, "wait for it, then start again", "plan %q is not complete", sanitize.Line(id))
			}
			settings.Plans = append(settings.Plans, api.WorkflowPlanReference{PlanID: plan.ID, Hash: plan.Hash})
		}
	}
	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return err
	}
	rule, envTotal, err := shared.TargetRule(ctx, client, renv, o.on, o.except, o.groups)
	if err != nil {
		return err
	}
	set, err := shared.PreviewRule(ctx, client, rule)
	if err != nil {
		return err
	}
	request := &shared.RunRequest{Rule: rule, Title: "Run on", EnvName: renv.Scope.Env, EnvTotal: envTotal}
	protected := shared.ProtectedEnvsOf(f, renv.Index, set.Hosts)
	shared.ShowPreview(f, renv.Scope, request, set, renv.Index, protected)
	shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Workflow  %s, version %d", sanitize.Line(workflow.Name), settings.Version))
	shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("  Batches   %d host(s) at a time", settings.BatchSize))
	for _, plan := range settings.Plans {
		shared.WriteLine(f.Streams.ErrOut, "  Plan      "+sanitize.Line(plan.PlanID))
	}
	if f.DryRun() {
		shared.WriteLine(f.Streams.ErrOut, "Dry run: nothing was started.")

		return nil
	}
	if err := shared.ConfirmRun(f, request, set, protected, "Start the workflow run?"); err != nil {
		return err
	}
	// The hosts are sent by ID, so that the run has exactly those shown.
	for _, host := range set.Hosts {
		settings.HostIDs = append(settings.HostIDs, host.Metadata.ID)
	}
	run, err := sendWorkflowStart(ctx, f, workflows, workflow, settings)
	if err != nil {
		return err
	}
	id := sanitize.Line(run.ID)
	shared.WriteLine(f.Streams.ErrOut, "Workflow run "+id+" requested.")
	if err := printWorkflowRun(command, f, workflows, printer, run); err != nil {
		return err
	}
	if run.State == workflowPendingApproval {
		shared.WriteLine(f.Streams.ErrOut, "The run waits for approval; nothing is sent yet. An owner other than the person who started it decides, or the only owner with a fresh code:")
		shared.WriteLine(f.Streams.ErrOut, "  "+approveCommand(run))

		return clierr.Reported(clierr.ExitApprovalPending)
	}
	shared.WriteLine(f.Streams.ErrOut, "Follow it with: machinarchy workflows status "+id)

	return nil
}

// sendWorkflowStart starts the run once, under the person's key or a new one.
func sendWorkflowStart(ctx context.Context, f *cli.Factory, workflows api.WorkflowClient, workflow *api.Workflow,
	settings api.WorkflowRunSettings) (*api.WorkflowRun, error) {
	given := settings.IdempotencyKey
	if given == "" {
		settings.IdempotencyKey = shared.NewIdempotencyKey()
	}
	run, err := workflows.StartWorkflowRun(ctx, workflow.ID, settings)
	if err != nil {
		unanswered := shared.ReportUnanswered(f, err, "workflow.start", msg.Vars{"key": settings.IdempotencyKey,
			"name": sanitize.Line(workflow.Name), "version": strconv.FormatUint(settings.Version, 10)})
		switch {
		case unanswered != nil:
			return nil, unanswered
		case shared.KeyReused(err):
			return nil, clierr.Newf(clierr.ExitConflict, "use a new --idempotency-key for a different start; `machinarchy workflows runs` shows the runs there are",
				"this --idempotency-key was already used for a different start: another workflow, version, set of hosts or setting. Nothing ran")
		}

		return nil, fmt.Errorf("start workflow run: %w", err)
	}
	if given != "" && run.IdempotencyKey != given {
		shared.WriteLine(f.Streams.ErrOut, "Warning: the server ignored --idempotency-key. The run was created; starting it again would run it again.")
	}

	return run, nil
}

func newWorkflowsRunsCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "runs NAME",
		Short:   "List the runs of a workflow, newest first",
		Example: "  machinarchy workflows runs restart-web",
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
			runs, err := shared.Collect(func(cursor string) (api.Page[api.WorkflowRunSummary], error) {
				return client.ListWorkflowRuns(command.Context(), workflow.ID, cursor)
			})
			if err != nil {
				return fmt.Errorf("list workflow runs: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(runs)
			}
			if f.Config().Quiet() {
				ids := make([]string, len(runs))
				for i, run := range runs {
					ids[i] = sanitize.Line(run.ID)
				}

				return printer.IDs(ids)
			}
			if len(runs) == 0 {
				shared.WriteLine(command.OutOrStdout(), "No runs of this workflow yet.")

				return nil
			}
			rows := make([][]string, len(runs))
			for i, r := range runs {
				rows[i] = []string{sanitize.Line(r.ID), fmt.Sprint(r.Version), sanitize.Line(r.State),
					fmt.Sprint(r.Hosts), fmt.Sprint(r.TotalFailures), shared.LocalTime(r.CreatedAt)}
			}

			return printer.Table([]string{"RUN", "VERSION", "STATE", "HOSTS", "FAILED", "STARTED"}, rows)
		},
	}
}

// newWorkflowRunCommand reads a run, or with an action changes it first.
func newWorkflowRunCommand(f *cli.Factory, name, action, short, long string) *cobra.Command {
	var step string
	command := &cobra.Command{
		Use:     name + " RUN-ID",
		Short:   short,
		Long:    short + ".\n\n" + long,
		Example: "  machinarchy workflows " + name + " 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not a workflow run ID", sanitize.Line(args[0]))
			}

			return runWorkflowRun(command, f, action, args[0], step)
		},
	}
	if action == "approve" || action == "reject" {
		// Never taken from the server, so a decision about one step cannot cover
		// another.
		command.Flags().StringVar(&step, "step", "", "ID of the approval step the run waits at")
	}

	return command
}

func runWorkflowRun(command *cobra.Command, f *cli.Factory, action, id, step string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, workflows, err := workflowClient(command, f)
	if err != nil {
		return err
	}
	ctx := command.Context()
	run, err := workflows.GetWorkflowRun(ctx, id)
	if shared.NotFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "", "no workflow run %q (a server older than workflows answers the same)", sanitize.Line(id))
	}
	if err != nil {
		return fmt.Errorf("read workflow run: %w", err)
	}
	if action == "resume" && run.State == workflowPaused {
		// Failed hosts too: they may still have compensation to run.
		var ids []string
		for _, host := range run.Hosts {
			if host.State == workflowHostPending || host.State == workflowHostFailed {
				ids = append(ids, host.HostID)
			}
		}
		if len(ids) > 0 {
			renv, err := shared.NewRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			rule := api.TargetRule{Include: ids}
			set, err := client.PreviewTargets(ctx, rule)
			if err != nil {
				return fmt.Errorf("preview the hosts: %w", err)
			}
			showWorkflowRun(f.Streams.ErrOut, run)
			prompt := fmt.Sprintf("Resume the run on %d host(s)?", len(ids))
			if err := shared.ConfirmRun(f, &shared.RunRequest{Rule: rule, Title: "Resume on"}, set, shared.ProtectedEnvsOf(f, renv.Index, set.Hosts), prompt); err != nil {
				return err
			}
		}
	}
	if action != "" {
		if run, err = workflows.ChangeWorkflowRun(ctx, id, action, step); err != nil {
			return fmt.Errorf("%s workflow run: %w", action, err)
		}
	}

	return printWorkflowRun(command, f, workflows, printer, run)
}

func printWorkflowRun(command *cobra.Command, f *cli.Factory, client api.WorkflowClient, printer *output.Printer, run *api.WorkflowRun) error {
	switch {
	case f.Config().Quiet():
		shared.WriteLine(command.OutOrStdout(), sanitize.Line(run.ID))
	case printer.Format() != output.FormatTable:
		return printer.Document(run)
	default:
		showWorkflowRun(command.OutOrStdout(), run)
		if run.State == workflowPendingApproval {
			writeRunCautions(command.Context(), command.OutOrStdout(), client, run)
		}
	}

	return nil
}

func approveCommand(run *api.WorkflowRun) string {
	line := "machinarchy workflows approve " + sanitize.Line(run.ID)
	if run.WaitingStep != nil && *run.WaitingStep != "" {
		line += " --step " + sanitize.Line(*run.WaitingStep)
	}

	return line
}

// showWorkflowRun prints a run for people: batches, then each stage and step
// with the hosts that are running, failed or skipped. Every string from the
// server is sanitized.
func showWorkflowRun(out io.Writer, r *api.WorkflowRun) {
	shared.WriteLine(out, fmt.Sprintf("Workflow run %s: %s", sanitize.Line(r.ID), sanitize.Line(r.State)))
	if r.Reason != "" {
		shared.WriteLine(out, "Reason: "+sanitize.Line(r.Reason))
	}
	shared.WriteLine(out, fmt.Sprintf("Workflow %s, version %d, %d host(s) a batch, pauses at %d failure(s), ends %s",
		sanitize.Line(r.WorkflowName), r.Version, r.BatchSize, r.FailureThreshold, shared.LocalTime(r.ExpiresAt)))
	shared.WriteLine(out, fmt.Sprintf("Failed hosts: %d (%d since the last resume).", r.TotalFailures, r.Failures))
	if r.State == workflowPendingApproval {
		shared.WriteLine(out, "Approve with: "+approveCommand(r))
	}
	if r.Approval != nil && r.Approval.Note != "" {
		shared.WriteLine(out, "Before the first step: "+sanitize.Line(r.Approval.Note))
	}
	for _, step := range r.StepApprovals {
		if step.Approval.Note != "" {
			shared.WriteLine(out, fmt.Sprintf("At step %s: %s", sanitize.Line(step.StepID), sanitize.Line(step.Approval.Note)))
		}
	}
	shared.WriteLine(out, "")
	names := map[string]string{}
	for _, host := range r.Hosts {
		name := host.Name
		if name == "" {
			name = host.HostID
		}
		names[host.HostID] = sanitize.Line(name)
	}
	for _, batch := range r.Batches {
		shared.WriteLine(out, fmt.Sprintf("Batch %d  %s  %d host(s), %d succeeded, %d failed",
			batch.Number, sanitize.Line(batch.State), batch.Hosts, batch.Succeeded, batch.Failed))
	}
	for _, stage := range r.Stages {
		line := fmt.Sprintf("Stage %d", stage.Number)
		if stage.Parallel {
			line += " (parallel)"
		}
		shared.WriteLine(out, "")
		shared.WriteLine(out, line)
		for _, step := range stage.Steps {
			showWorkflowStep(out, "  ", step, names)
			for _, compensation := range step.Compensation {
				showWorkflowStep(out, "    compensation ", compensation, names)
			}
		}
	}
}

// showWorkflowStep prints the counts of one step and names the hosts that are
// not simply done.
func showWorkflowStep(out io.Writer, indent string, step api.WorkflowStep, names map[string]string) {
	counts := map[string]int{}
	notes := map[string][]string{}
	for _, result := range step.Hosts {
		state := sanitize.Line(result.State)
		counts[state]++
		if state == "succeeded" {
			continue
		}
		host := names[result.HostID]
		if host == "" {
			host = sanitize.Line(result.HostID)
		}
		if result.ErrorClass != "" {
			host += " (" + sanitize.Line(result.ErrorClass) + ")"
		}
		notes[state] = append(notes[state], host)
	}
	states := make([]string, 0, len(counts))
	for state := range counts {
		states = append(states, state)
	}
	slices.Sort(states)
	summary := make([]string, len(states))
	for i, state := range states {
		summary[i] = fmt.Sprintf("%d %s", counts[state], state)
	}
	if len(summary) == 0 {
		summary = []string{"not started"}
	}
	shared.WriteLine(out, fmt.Sprintf("%s%s (%s): %s", indent, sanitize.Line(step.ID), sanitize.Line(step.Kind), strings.Join(summary, ", ")))
	for _, state := range states {
		if len(notes[state]) > 0 {
			shared.WriteLine(out, fmt.Sprintf("%s  %s: %s", indent, state, strings.Join(notes[state], ", ")))
		}
	}
}
