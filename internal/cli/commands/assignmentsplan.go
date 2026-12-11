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

	return followPlan(command, f, printer, client, configurations, plan, assignment, len(args) == 1, waitTimeout)
}

// followPlan waits for a plan and shows it. requested says that this command
// asked for it.
func followPlan(command *cobra.Command, f *cli.Factory, printer *output.Printer, client api.Client, configurations api.ConfigurationClient,
	plan *api.ConfigPlan, assignment string, requested bool, waitTimeout time.Duration) error {
	ctx := command.Context()
	quiet := f.Config().Quiet()
	if err := checkPlan(plan); err != nil {
		return err
	}
	id := sanitize.Line(plan.ID)
	again := "machinarchy assignments plan --id " + id
	switch {
	case quiet:
		writeLine(command.OutOrStdout(), id) // a script keeps the ID, however waiting ends
	case requested:
		writeLine(f.Streams.ErrOut, "Plan "+id+" requested. No host is changed.")
	}

	if plan.State == planPending {
		if held := heldRuns(ctx, client, planRunIDs(plan)); len(held) > 0 {
			writeLine(f.Streams.ErrOut, "The plan waits for approval and has not observed these hosts. An owner other than the person who requested it decides:")
			for _, run := range held {
				writeLine(f.Streams.ErrOut, "  machinarchy run "+run+" --approve")
			}
			writeLine(f.Streams.ErrOut, "Then read it with: "+again)

			return clierr.Reported(clierr.ExitApprovalPending)
		}
		id := plan.ID
		watch := watched[*api.ConfigPlan]{noun: "plan", check: checkPlan, counts: planCounts,
			read:    func(ctx context.Context) (*api.ConfigPlan, error) { return configurations.GetConfigPlan(ctx, id) },
			pending: func(p *api.ConfigPlan) bool { return p.State == planPending }}
		var err error
		if plan, err = watchConfig(command, f, watch, plan, waitTimeout, quiet); err != nil {
			return reportConfigWatchEnd(f, "plan", again, waitTimeout, err)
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

func planRunIDs(plan *api.ConfigPlan) []string {
	var ids []string
	for _, host := range plan.Hosts {
		ids = append(ids, host.OperationID)
	}

	return ids
}

// heldRuns lists, once each, the runs that wait for approval. A run that cannot
// be read is left out: it is then only waited for.
func heldRuns(ctx context.Context, client api.Client, operations []string) []string {
	var seen, held []string
	for _, id := range operations {
		if id == "" || slices.Contains(seen, id) {
			continue
		}
		seen = append(seen, id)
		if op, err := client.GetOperation(ctx, id); err == nil && op != nil && op.Status.State == "PendingApproval" {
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

// watched is what waiting for a plan or an apply needs to know about it.
type watched[T any] struct {
	noun    string
	read    func(context.Context) (T, error)
	check   func(T) error
	pending func(T) bool
	counts  func(T) ui.Counts
}

// watchConfig polls until the work is no longer pending. It ends early, with a
// *watchEnd, as watchRun does.
func watchConfig[T any](command *cobra.Command, f *cli.Factory, w watched[T], first T,
	waitTimeout time.Duration, quiet bool) (T, error) {
	var none T
	ctx := command.Context()
	sink := f.Streams.ErrOut
	if quiet {
		sink = io.Discard
	}
	progress := ui.NewProgress(sink, f.Style(), ui.IsTerminal(f.Streams.ErrOut), f.Now)
	last := w.counts(first)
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

			return none, &watchEnd{kind: errStoppedWatching}
		case <-timeout:
			progress.Finish(last)

			return none, &watchEnd{kind: errWaitTimeout}
		case <-time.After(pollInterval << min(failures, 3)):
		}

		next, err := w.read(ctx)
		switch {
		case err == nil:
			if err := w.check(next); err != nil {
				return none, err
			}
			failures = 0
			last = w.counts(next)
			if !w.pending(next) {
				progress.Finish(last)

				return next, nil
			}
			progress.Update(last)
		case ctx.Err() != nil:
			progress.Finish(last)

			return none, &watchEnd{kind: errStoppedWatching}
		case !transientPollError(err):
			progress.Finish(last)

			return none, fmt.Errorf("read %s: %w", w.noun, err)
		default:
			if failures++; failures >= maxPollFailures {
				progress.Finish(last)

				return none, &watchEnd{kind: errLostContact, cause: err}
			}
		}
	}
}

// reportConfigWatchEnd says how to come back to work that goes on without the
// command.
func reportConfigWatchEnd(f *cli.Factory, noun, again string, waitTimeout time.Duration, err error) error {
	var end *watchEnd
	if !errors.As(err, &end) {
		return err
	}
	var text string
	var code int
	switch {
	case errors.Is(end.kind, errStoppedWatching):
		text, code = "Stopped waiting. The "+noun+" keeps going.", clierr.ExitInterrupted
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
			totals[writePlanItem(out, item)]++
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
	writePlanPolicies(out, plan.ConfigPolicies)
	writePlanImpact(out, plan.Impact)
	switch {
	case plan.State == planExpired:
		writeLine(out, "Output retention cleared results. Request a new plan.")
	case plan.State == planComplete && plan.Hash == "":
		writeLine(out, "Statuses only: seeing what differs needs runs:execute.")
	case plan.Hash != "":
		writeLine(out, "Hash "+sanitize.Line(plan.Hash))
	}
}

// writePlanPolicies prints what the config policies said. A server that does
// not evaluate them sends nothing, and a workspace without any prints nothing.
func writePlanPolicies(out io.Writer, result *api.ConfigPlanPolicies) {
	switch {
	case result == nil:
		return
	case !result.Evaluated:
		writeLine(out, "Config policies: this plan was not evaluated.")
		return
	case len(result.Policies) == 0:
		return
	}
	checked := 0
	for _, p := range result.Policies {
		if !p.NotEvaluated {
			checked++
		}
	}
	writeLine(out, fmt.Sprintf("Config policies: %d checked, %d violations (the plan blocks nothing).", checked, result.TotalViolations))
	for _, p := range result.Policies {
		if p.NotEvaluated {
			writeLine(out, fmt.Sprintf("  %s revision %d: not evaluated, its rules could not be read", sanitize.Line(p.Name), p.Revision))
		}
	}
	for _, v := range result.Violations {
		line := fmt.Sprintf("  %s revision %d, rule %s (%s)", sanitize.Line(v.Name), v.Revision, sanitize.Line(v.RuleID), sanitize.Line(v.Check))
		if v.ItemID != "" {
			line += ": item " + sanitize.Line(v.ItemID)
		}
		writeLine(out, line)
	}
	if more := result.TotalViolations - len(result.Violations); more > 0 {
		writeLine(out, fmt.Sprintf("  and %d more", more))
	}
}

// writePlanImpact prints what is declared to depend on the hosts the plan may
// change. A server that keeps no relationships sends nothing.
func writePlanImpact(out io.Writer, impact *api.ConfigPlanImpact) {
	if impact == nil {
		return
	}
	if len(impact.Relationships) == 0 && !impact.Truncated {
		writeLine(out, "Impact: no declared relationship leads to a host this plan may change. Others may still depend on them.")
		return
	}
	writeLine(out, "Impact, from declared relationships only (they block nothing):")
	end := func(e api.ConfigPlanImpactEnd) string {
		if e.Service == "" {
			return sanitize.Line(e.Name)
		}
		return sanitize.Line(e.Name) + " (" + sanitize.Line(e.Service) + ")"
	}
	for _, r := range impact.Relationships {
		writeLine(out, fmt.Sprintf("  %s depends on %s, distance %d", end(r.From), end(r.To), r.Distance))
	}
	if impact.Truncated {
		writeLine(out, "  The list is incomplete: it stops at a distance or entry limit.")
	}
}

// writePlanItem prints one observed item and returns the status it showed.
func writePlanItem(out io.Writer, item api.ConfigPlanItem) string {
	status := sanitize.Line(item.Status)
	if itemInConflict(item) {
		status = itemConflict
	}
	line := fmt.Sprintf("  %s (%s)  %s", sanitize.Line(item.ID), sanitize.Line(item.Type), status)
	if item.Error != nil && !itemInConflict(item) {
		line += ": " + sanitize.Line(item.Error.Class)
		if item.Error.Message != "" {
			line += ", " + sanitize.Line(item.Error.Message)
		}
	}
	if len(item.Requires) > 0 {
		line += " (after " + sanitize.Line(strings.Join(item.Requires, ", ")) + ")"
	}
	writeLine(out, line)
	if len(item.Dependents) > 0 {
		writeLine(out, "      required by: "+sanitize.Line(strings.Join(item.Dependents, ", ")))
	}
	for _, c := range item.Conflicts {
		writeLine(out, fmt.Sprintf("      also in assignment %s, item %s", sanitize.Line(c.AssignmentName), sanitize.Line(c.OtherItemID)))
	}
	writeItemChanges(out, item.Changes, item.Truncated)

	return status
}

func writeItemChanges(out io.Writer, changes []api.ConfigItemChange, truncated bool) {
	for _, c := range changes {
		writeLine(out, fmt.Sprintf("      %s: %s -> %s", sanitize.Line(c.Property),
			valueOrDash(sanitize.Line(c.From)), valueOrDash(sanitize.Line(c.To))))
	}
	if truncated {
		writeLine(out, "      (some details were cut)")
	}
}
