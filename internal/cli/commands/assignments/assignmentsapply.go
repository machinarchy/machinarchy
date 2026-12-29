package assignments

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

func newAssignmentApplyCommand(f *cli.Factory) *cobra.Command {
	var status bool
	var waitTimeout time.Duration
	var rollout api.ConfigRolloutSettings
	var healthGate bool
	var healthDelay time.Duration
	command := &cobra.Command{
		Use:   "apply PLAN-ID",
		Short: "Change the hosts as a plan showed",
		Long: "Shows the plan, asks, and changes the drifted items it found, then waits and shows each result. An item\n" +
			"on a host that changed since the plan is refused with stale_plan and nothing is written for it. Applying\n" +
			"the same plan again reports unchanged for what is already as planned. --status reads the latest apply of\n" +
			"the plan and changes nothing. Needs runs:execute, except --status.\n\n" +
			"With --batch-size the server changes that many hosts at a time and pauses when --failure-threshold hosts\n" +
			"(default 1) have failed. The command then starts the rollout and returns; follow it with\n" +
			"`assignments rollout show`. --canary-size first changes that many hosts on their own; if any of\n" +
			"them fails, the rollout is aborted. --health-gate waits after each batch but the last\n" +
			"(--health-gate-delay, default 1m), observes every item on its hosts and pauses the rollout unless all are\n" +
			"compliant.\n\n" +
			"Exit code: 0 every item is changed or unchanged, 8 some hosts failed, 9 all hosts failed, 10 waits for\n" +
			"approval, 5 --wait-timeout elapsed, 1 results expired. With nothing to apply, the plan's exit code.",
		Example: "  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10\n" +
			"  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10 --yes --wait-timeout 5m\n" +
			"  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10 --batch-size 10 --failure-threshold 3\n" +
			"  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10 --batch-size 10 --canary-size 1\n" +
			"  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10 --batch-size 10 --health-gate --health-gate-delay 5m\n" +
			"  machinarchy assignments apply 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10 --status -o json",
		Args:        cobra.ExactArgs(1),
		Annotations: map[string]string{cli.AnnotationDryRun: "true"},
		RunE: func(command *cobra.Command, args []string) error {
			switch {
			case !target.GroupRef(args[0]):
				return clierr.Usagef("%q is not a plan ID", sanitize.Line(args[0]))
			case waitTimeout < 0:
				return clierr.Usagef("--wait-timeout cannot be negative")
			}
			batched := command.Flags().Changed("batch-size")
			switch {
			case batched && rollout.BatchSize < 1:
				return clierr.Usagef("--batch-size is at least 1")
			case command.Flags().Changed("failure-threshold") && (!batched || rollout.FailureThreshold < 1):
				return clierr.Usagef("--failure-threshold is at least 1 and needs --batch-size")
			case command.Flags().Changed("canary-size") && (!batched || rollout.CanarySize < 1):
				return clierr.Usagef("--canary-size is at least 1 and needs --batch-size")
			case healthGate && !batched:
				return clierr.Usagef("--health-gate needs --batch-size")
			case command.Flags().Changed("health-gate-delay") && (!healthGate || healthDelay < 0 || healthDelay > time.Hour || healthDelay%time.Second != 0):
				return clierr.Usagef("--health-gate-delay is whole seconds from 0s to 1h and needs --health-gate")
			case batched && (status || waitTimeout > 0):
				return clierr.Usagef("--batch-size starts a rollout and does not wait; drop --status and --wait-timeout")
			}

			if healthGate {
				rollout.HealthGate = &api.RolloutHealthGate{}
				if command.Flags().Changed("health-gate-delay") {
					seconds := int(healthDelay / time.Second)
					rollout.HealthGate.DelaySeconds = &seconds
				}
			}

			return runAssignmentApply(command, f, args[0], status, waitTimeout, rollout)
		},
	}
	command.Flags().BoolVar(&status, "status", false, "Read the latest apply of the plan instead of applying it")
	command.Flags().DurationVar(&waitTimeout, "wait-timeout", 0, "Stop waiting after this long (exit 5); the apply keeps going")
	command.Flags().IntVar(&rollout.BatchSize, "batch-size", 0, "Roll out this many hosts at a time")
	command.Flags().IntVar(&rollout.FailureThreshold, "failure-threshold", 0, "Pause the rollout when this many hosts failed (default 1)")
	command.Flags().IntVar(&rollout.CanarySize, "canary-size", 0, "Change this many hosts first; abort the rollout if any fails")
	command.Flags().BoolVar(&healthGate, "health-gate", false, "Check each batch before the next; pause the rollout if a check fails")
	command.Flags().DurationVar(&healthDelay, "health-gate-delay", time.Minute, "Wait this long after a batch before checking it")

	return command
}

//nolint:gocognit // predates the limit; split when next reworked
func runAssignmentApply(command *cobra.Command, f *cli.Factory, planID string, status bool, waitTimeout time.Duration,
	rollout api.ConfigRolloutSettings) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, configurations, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	ctx := command.Context()
	quiet := f.Config().Quiet()

	var apply *api.ConfigApply
	if status {
		apply, err = configurations.GetConfigApply(ctx, planID)
		if shared.NotFound(err) {
			return clierr.Newf(clierr.ExitNotFound, "apply it with: machinarchy assignments apply "+sanitize.Line(planID),
				"no apply of plan %q", sanitize.Line(planID))
		}
		if err != nil {
			return fmt.Errorf("read apply: %w", err)
		}
	} else if apply, err = submitApply(command, f, client, configurations, planID, rollout); err != nil || apply == nil {
		return err
	}
	if err := checkApply(apply); err != nil {
		return err
	}
	if !status && rollout.BatchSize > 0 {
		return reportStartedRollout(command, f, client, configurations, apply)
	}
	id := sanitize.Line(apply.PlanID)
	again := "machinarchy assignments apply " + id + " --status"
	switch {
	case quiet:
		shared.WriteLine(command.OutOrStdout(), id)
	case !status:
		shared.WriteLine(f.Streams.ErrOut, "Apply of plan "+id+" requested.")
	}

	if apply.State == shared.ApplyPending && apply.RolloutID != "" {
		// A rollout is watched and decided on its own, not run by run.
		shared.WriteLine(f.Streams.ErrOut, "This apply is a rollout; see it with: machinarchy assignments rollout show "+sanitize.Line(apply.RolloutID))
		if !quiet {
			if printer.Format() != output.FormatTable {
				return printer.Document(apply)
			}
			showApply(command.OutOrStdout(), apply)
		}

		return nil
	}
	if apply.State == shared.ApplyPending {
		var runs []string
		for _, host := range apply.Hosts {
			runs = append(runs, host.OperationID)
		}
		if held := heldRuns(ctx, client, runs); len(held) > 0 {
			shared.WriteLine(f.Streams.ErrOut, "The apply waits for approval; these runs change nothing yet. An owner other than the person who requested it decides, or the only owner with a fresh code:")
			for _, run := range held {
				shared.WriteLine(f.Streams.ErrOut, "  machinarchy run "+run+" --approve")
			}
			shared.WriteLine(f.Streams.ErrOut, "Then read it with: "+again)

			return clierr.Reported(clierr.ExitApprovalPending)
		}
		watch := watched[*api.ConfigApply]{noun: "apply", check: checkApply, counts: applyCounts,
			read: func(ctx context.Context) (*api.ConfigApply, error) {
				return configurations.GetConfigApply(ctx, apply.PlanID)
			},
			pending: func(a *api.ConfigApply) bool { return a.State == shared.ApplyPending }}
		finished, err := watchConfig(command, f, watch, apply, waitTimeout, quiet)
		if err != nil {
			var end *shared.WatchEnd
			if errors.As(err, &end) {
				for _, run := range unfinishedRuns(apply) {
					shared.WriteLine(f.Streams.ErrOut, "Cancel it with: machinarchy run "+run+" --cancel")
				}
			}

			return reportConfigWatchEnd(f, "apply", again, waitTimeout, err)
		}
		apply = finished
	}

	if !quiet {
		if printer.Format() != output.FormatTable {
			if err := printer.Document(apply); err != nil {
				return err
			}
		} else {
			showApply(command.OutOrStdout(), apply)
			writeAgentLines(ctx, configurations, command.OutOrStdout(), apply.AssignmentID, refusedApplyHosts(apply))
		}
	}
	if code := applyExitCode(apply); code != clierr.ExitOK {
		return clierr.Reported(code)
	}

	return nil
}

// submitApply shows the plan, asks and applies it. It returns no apply when
// there is nothing to send: the plan found no drift, or --dry-run.
func submitApply(command *cobra.Command, f *cli.Factory, client api.Client, configurations api.ConfigurationClient,
	planID string, rollout api.ConfigRolloutSettings) (*api.ConfigApply, error) {
	ctx := command.Context()
	plan, err := configurations.GetConfigPlan(ctx, planID)
	if shared.NotFound(err) {
		return nil, clierr.Newf(clierr.ExitNotFound, "request one with: machinarchy assignments plan NAME", "no plan %q", sanitize.Line(planID))
	}
	if err != nil {
		return nil, fmt.Errorf("read plan: %w", err)
	}
	if err := checkPlan(plan); err != nil {
		return nil, err
	}
	again := "machinarchy assignments plan --id " + sanitize.Line(plan.ID)
	switch {
	case plan.State != shared.PlanComplete:
		return nil, clierr.Newf(clierr.ExitConflict, again, "the plan is %s, not complete", sanitize.Line(plan.State))
	case plan.Hash == "":
		return nil, clierr.Newf(clierr.ExitAuth, "ask for runs:execute", "applying a plan needs runs:execute")
	}

	var ids []string
	items := 0
	for _, host := range plan.Hosts {
		drifted := 0
		for _, item := range host.Items {
			if host.State == shared.PlanHostObserved && item.Status == shared.ItemDrifted {
				drifted++
			}
		}
		if drifted > 0 {
			ids, items = append(ids, host.HostID), items+drifted
		}
	}
	// The plan goes to stderr: stdout carries the result of the apply.
	showPlan(f.Streams.ErrOut, plan, "")
	writeAgentLines(ctx, configurations, f.Streams.ErrOut, plan.AssignmentID, refusedPlanHosts(plan))
	if len(ids) == 0 {
		shared.WriteLine(f.Streams.ErrOut, "Nothing to apply: the plan found no drifted item.")
		// A failed host or a conflict is not "nothing to do".
		if code := planExitCode(plan); code != clierr.ExitOK {
			return nil, clierr.Reported(code)
		}

		return nil, nil
	}

	renv, err := shared.NewRunEnv(ctx, f, client)
	if err != nil {
		return nil, err
	}
	rule := api.TargetRule{Include: ids}
	set, err := shared.PreviewRule(ctx, client, rule)
	if err != nil {
		return nil, err
	}
	if f.DryRun() {
		shared.WriteLine(f.Streams.ErrOut, "Dry run: nothing was changed.")

		return nil, nil
	}
	prompt := fmt.Sprintf("Change %d item(s) on %d host(s)?", items, len(ids))
	if rollout.BatchSize > 0 {
		prompt = fmt.Sprintf("Change %d item(s) on %d host(s), %d host(s) at a time?", items, len(ids), rollout.BatchSize)
	}
	if rollout.CanarySize > 0 {
		prompt = fmt.Sprintf("Change %d item(s) on %d host(s), %d canary host(s) first, then %d at a time?",
			items, len(ids), rollout.CanarySize, rollout.BatchSize)
	}
	if err := shared.ConfirmRun(f, &shared.RunRequest{Rule: rule, Title: "Apply to"}, set, shared.ProtectedEnvsOf(f, renv.Index, set.Hosts), prompt); err != nil {
		return nil, err
	}

	var apply *api.ConfigApply
	if rollout.BatchSize > 0 {
		apply, err = configurations.StartConfigRollout(ctx, plan.ID, plan.Hash, rollout)
	} else {
		apply, err = configurations.ApplyConfigPlan(ctx, plan.ID, plan.Hash)
	}
	var apiErr *api.Error
	switch {
	case shared.NotFound(err):
		return nil, clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot apply plans (it may predate applies)")
	case errors.As(err, &apiErr):
		return nil, fmt.Errorf("apply plan: %w", err)
	case err != nil:
		// Without a reply it is not known whether the apply exists.
		shared.WriteLine(f.Streams.ErrOut, "The server did not answer. Check whether the apply exists: machinarchy assignments apply "+
			sanitize.Line(plan.ID)+" --status")

		return nil, fmt.Errorf("apply plan: %w", err)
	}

	return apply, nil
}

func checkApply(apply *api.ConfigApply) error {
	if apply == nil || apply.PlanID == "" || apply.State == "" {
		return clierr.Newf(clierr.ExitUnavailable, "check the server address with: machinarchy whoami",
			"the server did not answer with an apply")
	}

	return nil
}

func unfinishedRuns(apply *api.ConfigApply) []string {
	var runs []string
	for _, host := range apply.Hosts {
		if run := shared.ShortRunID(host.OperationID); host.State == shared.ApplyHostPending && !slices.Contains(runs, run) {
			runs = append(runs, run)
		}
	}

	return runs
}

func applyHostFailed(host api.ConfigApplyHost) bool {
	return host.State != shared.ApplyHostApplied || slices.ContainsFunc(host.Items, func(item api.ConfigApplyItem) bool {
		return item.Status != shared.ItemChanged && item.Status != shared.ItemUnchanged
	})
}

func applyCounts(apply *api.ConfigApply) ui.Counts {
	counts := ui.Counts{Total: len(apply.Hosts)}
	for _, host := range apply.Hosts {
		switch {
		case host.State == shared.ApplyHostPending:
			counts.Running++
		case applyHostFailed(host):
			counts.Done++
			counts.Failed++
		default:
			counts.Done++
			counts.OK++
		}
	}

	return counts
}

func applyExitCode(apply *api.ConfigApply) int {
	if apply.State != shared.ApplyComplete || len(apply.Hosts) == 0 {
		return clierr.ExitFailure
	}
	failed := applyCounts(apply).Failed + applyCounts(apply).Running
	switch {
	case failed == len(apply.Hosts):
		return clierr.ExitAllFailed
	case failed > 0:
		return clierr.ExitPartial
	}

	return clierr.ExitOK
}

// refusedApplyHosts are the hosts whose allow list refused something.
func refusedApplyHosts(apply *api.ConfigApply) []string {
	var ids []string
	for _, host := range apply.Hosts {
		if host.ErrorClass == taskNotAllowed || slices.ContainsFunc(host.Items, func(item api.ConfigApplyItem) bool { return itemNotAllowed(item.Error) }) {
			ids = append(ids, host.HostID)
		}
	}

	return ids
}

// showApply prints an apply for people; every string from the server or a host
// is sanitized.
func showApply(out io.Writer, apply *api.ConfigApply) {
	shared.WriteLine(out, fmt.Sprintf("Apply of plan %s: %s", sanitize.Line(apply.PlanID), sanitize.Line(apply.State)))
	shared.WriteLine(out, fmt.Sprintf("Assignment %s, revision %d, requested %s",
		sanitize.Line(apply.AssignmentID), apply.Revision, shared.LocalTime(apply.CreatedAt)))

	totals := map[string]int{}
	unknown, refused := false, false
	for _, host := range apply.Hosts {
		refused = refused || host.ErrorClass == taskNotAllowed
		state := sanitize.Line(host.State)
		if host.ErrorClass != "" {
			state += ": " + sanitize.Line(host.ErrorClass)
		}
		unknown = unknown || host.ErrorClass == "outcome_unknown"
		shared.WriteLine(out, "")
		shared.WriteLine(out, sanitize.Line(host.Name)+"  "+state)
		for _, item := range host.Items {
			totals[shared.WriteApplyItem(out, item)]++
			refused = refused || itemNotAllowed(item.Error)
		}
	}

	var counts []string
	for _, status := range []string{shared.ItemChanged, shared.ItemUnchanged, "failed", shared.ItemNotRun, "unknown", "skipped"} {
		if totals[status] > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", totals[status], status))
		}
	}
	shared.WriteLine(out, "")
	shared.WriteLine(out, fmt.Sprintf("Hosts: %d. Items: %s.", len(apply.Hosts), shared.ValueOrDash(strings.Join(counts, ", "))))
	writeAllowListHint(out, refused, apply.AssignmentID)
	switch {
	case apply.State == shared.ApplyExpired:
		shared.WriteLine(out, "Output retention cleared results. Request a new plan to see the hosts.")
	case unknown:
		shared.WriteLine(out, "Some outcomes are unknown. Request a new plan to see the hosts.")
	}
}
