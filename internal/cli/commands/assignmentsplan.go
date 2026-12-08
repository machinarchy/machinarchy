package commands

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
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// States and statuses of the plan API. Anything else a server sends counts as
// a failure, never as success.
const (
	planPending  = "pending"
	planComplete = "complete"
	planExpired  = "expired"

	planHostPending  = "pending"
	planHostObserved = "observed"

	itemCompliant = "compliant"
	itemDrifted   = "drifted"
	itemNotRun    = "not_run"
	itemConflict  = "conflict"
)

func newAssignmentPlanCommand(f *cli.Factory) *cobra.Command {
	var planID string
	var waitTimeout time.Duration
	command := &cobra.Command{
		Use:   "plan (NAME | --id PLAN-ID)",
		Short: "Show how the hosts of an assignment differ from it",
		Long: "Asks the server to observe the hosts the assignment matches now, waits, and shows each item on each host.\n" +
			"No host is changed. --id reads a plan requested earlier. Changes need runs:execute; without it you see\n" +
			"statuses only.\n\n" +
			"Exit code: 0 every item was observed (drift included), 7 items are in conflict with another assignment,\n" +
			"8 some hosts failed, 9 all hosts failed, 10 waits for approval, 5 --wait-timeout elapsed, 1 results expired.",
		Example: "  machinarchy assignments plan web-motd\n  machinarchy assignments plan web-motd --wait-timeout 2m -o json\n" +
			"  machinarchy assignments plan --id 5f0c6d1e-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args: cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			switch {
			case (len(args) == 1) == command.Flags().Changed("id"):
				return clierr.Usagef("name an assignment, or read a plan with --id")
			case len(args) == 0 && !target.GroupRef(planID):
				return clierr.Usagef("%q is not a plan ID", sanitize.Line(planID))
			case waitTimeout < 0:
				return clierr.Usagef("--wait-timeout cannot be negative")
			}

			return runAssignmentPlan(command, f, args, planID, waitTimeout)
		},
	}
	command.Flags().StringVar(&planID, "id", "", "Read this plan instead of requesting one")
	command.Flags().DurationVar(&waitTimeout, "wait-timeout", 0, "Stop waiting after this long (exit 5); the plan keeps going")

	return command
}

func runAssignmentPlan(command *cobra.Command, f *cli.Factory, args []string, planID string, waitTimeout time.Duration) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, configurations, err := configurationClient(command, f)
	if err != nil {
		return err
	}
	ctx := command.Context()
	quiet := f.Config().Quiet()

	var plan *api.ConfigPlan
	var assignment string
	if len(args) == 1 {
		a, err := findAssignment(ctx, configurations, args[0])
		if err != nil {
			return err
		}
		assignment = a.Name
		plan, err = configurations.PlanConfigAssignment(ctx, a.ID)
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot plan assignments (it may predate plans)")
		}
		if err != nil {
			return fmt.Errorf("plan assignment: %w", err)
		}
	} else {
		plan, err = configurations.GetConfigPlan(ctx, planID)
		var apiErr *api.Error
		if errors.As(err, &apiErr) && apiErr.Status == 404 {
			return clierr.Newf(clierr.ExitNotFound, "request one with: machinarchy assignments plan NAME", "no plan %q", sanitize.Line(planID))
		}
		if err != nil {
			return fmt.Errorf("read plan: %w", err)
		}
	}
	if err := checkPlan(plan); err != nil {
		return err
	}
	id := sanitize.Line(plan.ID)
	again := "machinarchy assignments plan --id " + id
	switch {
	case quiet:
		writeLine(command.OutOrStdout(), id) // a script keeps the ID, however waiting ends
	case len(args) == 1:
		writeLine(f.Streams.ErrOut, "Plan "+id+" requested. No host is changed.")
	}

	if plan.State == planPending {
		if held := heldRuns(ctx, client, plan); len(held) > 0 {
			writeLine(f.Streams.ErrOut, "The plan waits for approval and has not observed these hosts. An owner other than the person who requested it decides:")
			for _, run := range held {
				writeLine(f.Streams.ErrOut, "  machinarchy run "+run+" --approve")
			}
			writeLine(f.Streams.ErrOut, "Then read it with: "+again)

			return clierr.Reported(clierr.ExitApprovalPending)
		}
		if plan, err = watchPlan(command, f, configurations, plan, waitTimeout, quiet); err != nil {
			return reportPlanWatchEnd(f, again, waitTimeout, err)
		}
	}

	if !quiet {
		if printer.Format() != output.FormatTable {
			if err := printer.Document(plan); err != nil {
				return err
			}
		} else {
			showPlan(command.OutOrStdout(), plan, assignment)
		}
	}
	if code := planExitCode(plan); code != clierr.ExitOK {
		return clierr.Reported(code)
	}

	return nil
}

func checkPlan(plan *api.ConfigPlan) error {
	if plan == nil || plan.ID == "" || plan.State == "" {
		return clierr.Newf(clierr.ExitUnavailable, "check the server address with: machinarchy whoami",
			"the server did not answer with a plan")
	}

	return nil
}

// heldRuns lists the runs of a pending plan that wait for approval. A run that
// cannot be read is left out: the plan is then only waited for.
func heldRuns(ctx context.Context, client api.Client, plan *api.ConfigPlan) []string {
	var seen, held []string
	for _, host := range plan.Hosts {
		if host.OperationID == "" || slices.Contains(seen, host.OperationID) {
			continue
		}
		seen = append(seen, host.OperationID)
		if op, err := client.GetOperation(ctx, host.OperationID); err == nil && op != nil && op.Status.State == "PendingApproval" {
			held = append(held, shortRunID(op.ID))
		}
	}

	return held
}

func planCounts(plan *api.ConfigPlan) ui.Counts {
	counts := ui.Counts{Total: len(plan.Hosts)}
	for _, host := range plan.Hosts {
		switch {
		case host.State == planHostPending:
			counts.Running++
		case hostFailed(host):
			counts.Done++
			counts.Failed++
		default:
			counts.Done++
			counts.OK++
		}
	}

	return counts
}

// watchPlan polls until the plan is no longer pending. It ends early, with a
// *watchEnd, as watchRun does.
func watchPlan(command *cobra.Command, f *cli.Factory, client api.ConfigurationClient, plan *api.ConfigPlan,
	waitTimeout time.Duration, quiet bool) (*api.ConfigPlan, error) {
	ctx := command.Context()
	sink := f.Streams.ErrOut
	if quiet {
		sink = io.Discard
	}
	progress := ui.NewProgress(sink, f.Style(), ui.IsTerminal(f.Streams.ErrOut), f.Now)
	last := planCounts(plan)
	progress.Update(last)

	var timeout <-chan time.Time
	if waitTimeout > 0 {
		timer := time.NewTimer(waitTimeout)
		defer timer.Stop()
		timeout = timer.C
	}

	failures := 0
	for {
		select {
		case <-ctx.Done():
			progress.Finish(last)

			return nil, &watchEnd{kind: errStoppedWatching}
		case <-timeout:
			progress.Finish(last)

			return nil, &watchEnd{kind: errWaitTimeout}
		case <-time.After(pollInterval << min(failures, 3)):
		}

		next, err := client.GetConfigPlan(ctx, plan.ID)
		switch {
		case err == nil:
			if err := checkPlan(next); err != nil {
				return nil, err
			}
			failures = 0
			last = planCounts(next)
			if next.State != planPending {
				progress.Finish(last)

				return next, nil
			}
			progress.Update(last)
		case ctx.Err() != nil:
			progress.Finish(last)

			return nil, &watchEnd{kind: errStoppedWatching}
		case !transientPollError(err):
			progress.Finish(last)

			return nil, fmt.Errorf("read plan: %w", err)
		default:
			if failures++; failures >= maxPollFailures {
				progress.Finish(last)

				return nil, &watchEnd{kind: errLostContact, cause: err}
			}
		}
	}
}

func reportPlanWatchEnd(f *cli.Factory, again string, waitTimeout time.Duration, err error) error {
	var end *watchEnd
	if !errors.As(err, &end) {
		return err
	}
	var text string
	var code int
	switch {
	case errors.Is(end.kind, errStoppedWatching):
		text, code = "Stopped waiting. The plan keeps going.", clierr.ExitInterrupted
	case errors.Is(end.kind, errWaitTimeout):
		text, code = fmt.Sprintf("Still pending after %s.", waitTimeout), clierr.ExitWaitTimeout
	default:
		text, code = "Lost contact with the server: "+describeFailure(end.cause)+".", clierr.ExitUnavailable
	}
	writeLine(f.Streams.ErrOut, text+" Read it with: "+again)

	return clierr.Reported(code)
}

// itemInConflict reports an item that was not run only because another
// assignment manages the same target.
func itemInConflict(item api.ConfigPlanItem) bool {
	return item.Status == itemNotRun && item.Error != nil && item.Error.Class == itemConflict
}

func itemFailed(item api.ConfigPlanItem) bool {
	return item.Status != itemCompliant && item.Status != itemDrifted && !itemInConflict(item)
}

func hostFailed(host api.ConfigPlanHost) bool {
	return host.State != planHostObserved || slices.ContainsFunc(host.Items, itemFailed)
}

// planExitCode tells a failed, conflicting or unreadable plan apart. Failure
// outranks conflict.
func planExitCode(plan *api.ConfigPlan) int {
	if plan.State != planComplete {
		return clierr.ExitFailure
	}
	failed, conflicts := 0, false
	for _, host := range plan.Hosts {
		if hostFailed(host) {
			failed++
		}
		conflicts = conflicts || slices.ContainsFunc(host.Items, itemInConflict)
	}
	switch {
	case failed > 0 && failed == len(plan.Hosts):
		return clierr.ExitAllFailed
	case failed > 0:
		return clierr.ExitPartial
	case conflicts:
		return clierr.ExitConflict
	}

	return clierr.ExitOK
}

// showPlan prints a plan for people. Every string in it comes from the server
// or a host and is sanitized. assignment is empty when the plan was read by ID.
func showPlan(out io.Writer, plan *api.ConfigPlan, assignment string) {
	if assignment == "" {
		assignment = plan.AssignmentID
	}
	writeLine(out, fmt.Sprintf("Plan %s: %s", sanitize.Line(plan.ID), sanitize.Line(plan.State)))
	writeLine(out, fmt.Sprintf("Assignment %s, revision %d, requested %s",
		sanitize.Line(assignment), plan.Revision, scheduleTime(plan.CreatedAt)))

	totals := map[string]int{}
	for _, host := range plan.Hosts {
		state := sanitize.Line(host.State)
		if host.ErrorClass != "" {
			state += ": " + sanitize.Line(host.ErrorClass)
		}
		writeLine(out, "")
		writeLine(out, sanitize.Line(host.Name)+"  "+state)
		for _, item := range host.Items {
			status := sanitize.Line(item.Status)
			if itemInConflict(item) {
				status = itemConflict
			}
			totals[status]++
			line := fmt.Sprintf("  %s (%s)  %s", sanitize.Line(item.ID), sanitize.Line(item.Type), status)
			if item.Error != nil && !itemInConflict(item) {
				line += ": " + sanitize.Line(item.Error.Class)
				if item.Error.Message != "" {
					line += ", " + sanitize.Line(item.Error.Message)
				}
			}
			writeLine(out, line)
			for _, c := range item.Conflicts {
				writeLine(out, fmt.Sprintf("      also in assignment %s, item %s", sanitize.Line(c.AssignmentName), sanitize.Line(c.OtherItemID)))
			}
			for _, c := range item.Changes {
				writeLine(out, fmt.Sprintf("      %s: %s -> %s", sanitize.Line(c.Property),
					valueOrDash(sanitize.Line(c.From)), valueOrDash(sanitize.Line(c.To))))
			}
			if item.Truncated {
				writeLine(out, "      (some details were cut)")
			}
		}
	}

	var counts []string
	for _, status := range []string{itemCompliant, itemDrifted, itemConflict, "failed", itemNotRun} {
		if totals[status] > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", totals[status], status))
		}
	}
	writeLine(out, "")
	writeLine(out, fmt.Sprintf("Hosts: %d. Items: %s.", len(plan.Hosts), valueOrDash(strings.Join(counts, ", "))))
	switch {
	case plan.State == planExpired:
		writeLine(out, "Output retention cleared results. Request a new plan.")
	case plan.State == planComplete && plan.Hash == "":
		writeLine(out, "Statuses only: seeing what differs needs runs:execute.")
	case plan.Hash != "":
		writeLine(out, "Hash "+sanitize.Line(plan.Hash))
	}
}
