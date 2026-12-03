package commands

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// pendingApprovalText says that a run waits and what an owner does about it.
func pendingApprovalText(op *api.Operation) string {
	short := shortRunID(op.ID)
	text := fmt.Sprintf("Run %s waits for approval and has not started. An owner other than the person who started it decides:  machinarchy run %s --approve  (or --reject).", short, short)
	if op.Status.Approval != nil {
		text += " It is cancelled at " + op.Status.Approval.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC") + " if nobody decides."
	}

	return text
}

// reportPendingApproval ends `run` for a run the server accepted but holds for
// approval: nothing ran, so it is not a success, and the exit code says so.
func reportPendingApproval(command *cobra.Command, f *cli.Factory, op *api.Operation, quiet bool) error {
	if quiet {
		writeLine(command.OutOrStdout(), op.ID) // a script keeps the ID to approve later
	} else {
		if printer, err := f.Printer(command.OutOrStdout(), output.FormatTable); err == nil && printer.Format() != output.FormatTable {
			if err := printer.Document(op); err != nil {
				return err
			}
		} else {
			writeLine(f.Streams.ErrOut, pendingApprovalText(op))
		}
	}

	return clierr.Reported(clierr.ExitApprovalPending)
}

// decideRun is `run ID --approve|--reject` (owner). It shows what would run
// and where, and asks for confirmation as `run` does; the server refuses the
// person who started the run.
func decideRun(command *cobra.Command, f *cli.Factory, client api.Client, id string, o runOptions) error {
	ctx := command.Context()
	op, err := client.GetOperation(ctx, id)
	if err != nil {
		return fmt.Errorf("get run: %w", err)
	}
	if err := checkOperation(op, "GET /api/v1/managed/operations/"+id); err != nil {
		return err
	}
	short := shortRunID(op.ID)
	if op.Status.State != "PendingApproval" {
		return clierr.Newf(clierr.ExitConflict, "machinarchy run "+short, "run %s is not waiting for approval (it is %s)", short, strings.ToLower(sanitize.Line(op.Status.State)))
	}
	verb, prompt := "Approved", "Approve it? The run starts as shown."
	if o.reject {
		verb, prompt = "Rejected", "Reject it? Nothing runs."
	}
	if !f.Config().Quiet() {
		showPending(f, op)
	}
	if f.DryRun() {
		return nil
	}
	if err := f.RequireConfirmation(prompt); err != nil {
		return err
	}

	var decided *api.Operation
	if o.reject {
		decided, err = client.RejectOperation(ctx, id)
	} else {
		decided, err = client.ApproveOperation(ctx, id)
	}
	if err != nil {
		return fmt.Errorf("%s run %s: %w", strings.ToLower(strings.TrimSuffix(verb, "ed")), short, err)
	}
	if f.Config().Quiet() {
		writeLine(command.OutOrStdout(), decided.ID)

		return nil
	}
	if printer, perr := f.Printer(command.OutOrStdout(), output.FormatTable); perr == nil && printer.Format() != output.FormatTable {
		return printer.Document(decided)
	}
	next := ""
	if !o.reject {
		next = "  Watch it:  machinarchy run " + short + " --follow"
	}
	writeLine(f.Streams.ErrOut, fmt.Sprintf("%s run %s.%s", verb, short, next))

	return nil
}

// showPending prints the command and hosts of a run waiting for a decision.
func showPending(f *cli.Factory, op *api.Operation) {
	out := f.Streams.ErrOut
	short := shortRunID(op.ID)
	switch {
	case op.Spec.Run != nil && len(op.Spec.Run.Argv) > 0:
		writeLine(out, fmt.Sprintf("Run %s waits for approval: %s", short, sanitize.Line(strings.Join(op.Spec.Run.Argv, " "))))
	case op.Spec.Capability != nil && op.Spec.Capability.Name != "":
		writeLine(out, fmt.Sprintf("Run %s waits for approval: capability %s", short, sanitize.Line(op.Spec.Capability.Name)))
		// The input says what the capability does (which service, which action).
		if input := string(op.Spec.Capability.Input); input != "" && input != "{}" {
			writeLine(out, "Input: "+sanitize.Line(input))
		}
	default:
		writeLine(out, fmt.Sprintf("Run %s waits for approval.", short))
	}
	if op.Spec.Run != nil && op.Spec.Run.Retry != nil {
		writeLine(out, fmt.Sprintf("Retry: a failed host is tried up to %d times in all.", op.Spec.Run.Retry.MaxAttempts))
	}
	names := make([]string, len(op.Status.Targets))
	for i, target := range op.Status.Targets {
		names[i] = target.Spec.DisplayName
	}
	writeLine(out, fmt.Sprintf("Hosts (%d): %s", len(names), compressNames(names)))
	if op.Status.Approval != nil {
		writeLine(out, "Cancelled automatically at "+op.Status.Approval.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC")+" if nobody decides.")
	}
}
