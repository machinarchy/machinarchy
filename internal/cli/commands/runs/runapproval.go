package runs

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// decideRun is `run ID --approve|--reject` (owner). It shows what would run
// and where, and asks for confirmation as `run` does; the server refuses the
// person who started the run, unless they are the only owner and give a code.
func decideRun(command *cobra.Command, f *cli.Factory, client api.Client, id string, o shared.RunOptions) error {
	ctx := command.Context()
	op, err := client.GetOperation(ctx, id)
	if err != nil {
		return fmt.Errorf("get run: %w", err)
	}
	if err := shared.CheckOperation(op, "GET /api/v1/managed/operations/"+id); err != nil {
		return err
	}
	short := shared.ShortRunID(op.ID)
	if op.Status.State != "PendingApproval" {
		return clierr.Newf(clierr.ExitConflict, "machinarchy run "+short, "run %s is not waiting for approval (it is %s)", short, strings.ToLower(sanitize.Line(op.Status.State)))
	}
	action, verb, prompt := "approve", "Approved", "Approve it? The run starts as shown."
	if o.Reject {
		action, verb, prompt = "reject", "Rejected", "Reject it? Nothing runs."
	}
	// Preparing a host gives root on it, so its lines are shown also with --quiet:
	// nobody is asked about lines that were not shown.
	if capability := op.Spec.Capability(); !f.Config().Quiet() || (capability != nil && capability.Name == api.TaskExecutorPrepare) {
		showPending(f, op)
	} else if missing := shared.WhyItWaits(roleReason(op)); missing != "" {
		// Said with --quiet too: the approval takes the place of this right.
		shared.WriteLine(f.Streams.ErrOut, missing)
	}
	if f.DryRun() {
		return nil
	}
	if preparation, prepares := op.Spec.Capability().PrepareInput(); prepares && !o.Reject {
		err = confirmPreparation(ctx, f, client, op, preparation, prompt)
	} else {
		err = f.RequireConfirmation(prompt)
	}
	if err != nil {
		return err
	}

	var decided *api.Operation
	if o.Reject {
		decided, err = client.RejectOperation(ctx, id)
	} else {
		decided, err = client.ApproveOperation(ctx, id, shared.RoleMissingIn(op.Spec.ApprovalReasons))
	}
	if err != nil {
		return fmt.Errorf("%s run %s: %w", action, short, err)
	}
	if f.Config().Quiet() {
		shared.WriteLine(command.OutOrStdout(), decided.ID)

		return nil
	}
	if printer, perr := f.Printer(command.OutOrStdout(), output.FormatTable); perr == nil && printer.Format() != output.FormatTable {
		return printer.Document(decided)
	}
	next := ""
	if !o.Reject {
		next = "  Watch it:  machinarchy run " + short + " --follow"
	}
	if approval := decided.Status.Approval; !o.Reject && approval != nil && approval.Note != "" {
		shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("Run %s: %s.%s", short, sanitize.Line(approval.Note), next))

		return nil
	}
	shared.WriteLine(f.Streams.ErrOut, fmt.Sprintf("%s run %s.%s", verb, short, next))

	return nil
}

// confirmPreparation asks before root is given. The only owner confirms alone,
// so they name what gets root (ADR-133 §5). When the members cannot be read,
// that may be so, and the name is asked too: --yes never answers it.
func confirmPreparation(ctx context.Context, f *cli.Factory, client api.Client, op *api.Operation, preparation api.PrepareInput, prompt string) error {
	owners, err := shared.CountOwners(ctx, client)
	if err == nil && owners != 1 {
		return f.RequireConfirmation(prompt)
	}
	what := "Confirm it alone? Root is given as shown, and a code from your authenticator app is asked next."
	if err != nil {
		what = "Approve it? The members could not be read, so you may be the only owner. Root is given as shown."
	}
	names := make([]string, len(op.Status.Targets))
	for i, target := range op.Status.Targets {
		names[i] = target.Spec.DisplayName
	}

	return f.ConfirmRoot(what, shared.PrepareConfirmName(preparation, names))
}

// showPending prints the command and hosts of a run waiting for a decision.
func showPending(f *cli.Factory, op *api.Operation) {
	out := f.Streams.ErrOut
	short := shared.ShortRunID(op.ID)
	run, capability := op.Spec.Program(), op.Spec.Capability()
	writeReason(f, op)
	preparation, prepares := capability.PrepareInput()
	switch {
	case prepares:
		shared.WriteLine(out, fmt.Sprintf("Run %s waits for approval: prepare hosts for tasks that need root, with sudo", short))
		shared.WritePreparation(out, preparation, shared.PrepareHostNames(op))
	case run != nil && len(run.Argv) > 0:
		shared.WriteLine(out, fmt.Sprintf("Run %s waits for approval: %s", short, shared.CommandText(run.Argv)))
		writeHidden(out, "command", run.Argv...)
	case capability != nil:
		shared.WriteLine(out, fmt.Sprintf("Run %s waits for approval: capability %s", short, sanitize.Line(capability.Name)))
		// The input says what the capability does (which service, which action).
		if input := string(capability.Input); input != "" && input != "{}" {
			shared.WriteLine(out, "Input: "+sanitize.Line(input))
		}
	default:
		shared.WriteLine(out, fmt.Sprintf("Run %s waits for approval.", short))
	}
	if op.Spec.Retry != nil {
		shared.WriteLine(out, fmt.Sprintf("Retry: a failed host is tried up to %d times in all.", op.Spec.Retry.MaxAttempts))
	}
	names := make([]string, len(op.Status.Targets))
	for i, target := range op.Status.Targets {
		names[i] = target.Spec.DisplayName
	}
	shared.WriteLine(out, fmt.Sprintf("Hosts (%d): %s", len(names), compressNames(names)))
	for _, line := range strings.SplitAfter(shared.LeftOutText(op.Spec.LeftOut), "\n") {
		if line != "" {
			shared.WriteLine(out, strings.TrimSuffix(line, "\n"))
		}
	}
	if caution := shared.CautionForRun(run, capability); caution != nil {
		shared.WriteLine(out, "Careful: "+sanitize.Line(caution.On(names))+" "+caution.Then)
	}
	if why := shared.WhyItWaits(op.Spec.ApprovalReasons); why != "" {
		shared.WriteLine(out, why)
	}
	if op.Status.Approval != nil {
		shared.WriteLine(out, "Cancelled automatically at "+shared.LocalTime(op.Status.Approval.ExpiresAt)+" if nobody decides.")
	}
}

// roleReason is the reason "role" of a run alone, nothing without one.
func roleReason(op *api.Operation) []api.ApprovalReason {
	for _, reason := range op.Spec.ApprovalReasons {
		if reason.Code == "role" {
			return []api.ApprovalReason{reason}
		}
	}

	return nil
}

// writeHidden says that a text holds characters that are not printed, so that
// nobody approves something else than they read.
func writeHidden(out io.Writer, what string, parts ...string) {
	removed := 0
	for _, part := range parts {
		_, n := sanitize.Clean(part)
		removed += n
	}
	if removed > 0 {
		shared.WriteLine(out, fmt.Sprintf("Careful: this %s has characters that nobody sees (%d). They are left out here. Reject it if you do not know why they are there.", what, removed))
	}
}

// writeReason prints why a run was started, above what it runs.
func writeReason(f *cli.Factory, op *api.Operation) {
	if op.Spec.Reason != "" {
		shared.WriteLine(f.Streams.ErrOut, "Reason: "+sanitize.Line(op.Spec.Reason))
		writeHidden(f.Streams.ErrOut, "reason", op.Spec.Reason)
	}
}
