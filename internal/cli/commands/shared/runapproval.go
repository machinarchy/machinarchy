package shared

import (
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
)

// prepareTask gives root on a host; the only owner cannot confirm it.
const prepareTask = "executor.prepare"

// pendingApprovalText says that a run waits and what an owner does about it.
func PendingApprovalText(op *api.Operation) string {
	short := ShortRunID(op.ID)
	text := fmt.Sprintf("Run %s waits for approval and has not started. An owner other than the person who started it decides:  machinarchy run %s --approve  (or --reject).", short, short)
	if op.Status.Approval != nil {
		text += " It is cancelled at " + LocalTime(op.Status.Approval.ExpiresAt) + " if nobody decides."
	}

	return text
}

// SoleOwnerNote says what the only owner does about a held run: nobody else can
// approve it, so they confirm it, except where only a second person may. Only an
// owner signed in with a password can list members, so a refusal or a client
// without the call says nothing; the note is a hint, never an error.
func SoleOwnerNote(ctx context.Context, client api.Client, op *api.Operation) string {
	members, ok := client.(interface {
		ListMembers(ctx context.Context) ([]api.Member, error)
	})
	if !ok {
		return ""
	}
	list, err := members.ListMembers(ctx)
	if err != nil {
		return ""
	}
	owners := 0
	for _, member := range list {
		if member.Role == "owner" {
			owners++
		}
	}
	if owners != 1 {
		return ""
	}

	if op.Spec.Task.Name == prepareTask {
		return "Warning: this workspace has one owner, and preparing a host needs a second one to approve it, so it will be cancelled when the time runs out. Add a second owner:  machinarchy members"
	}

	return "You are the only owner, so nobody else can approve it. The same command confirms it, with a code from your authenticator app. With a second owner, they decide:  machinarchy members"
}

// ReportPendingApproval ends `run` for a run the server accepted but holds for
// approval: nothing ran, so it is not a success, and the exit code says so.
func ReportPendingApproval(command *cobra.Command, f *cli.Factory, client api.Client, op *api.Operation, quiet bool) error {
	if quiet {
		WriteLine(command.OutOrStdout(), op.ID) // a script keeps the ID to approve later
	} else {
		if printer, err := f.Printer(command.OutOrStdout(), output.FormatTable); err == nil && printer.Format() != output.FormatTable {
			if err := printer.Document(op); err != nil {
				return err
			}
		} else {
			WriteLine(f.Streams.ErrOut, PendingApprovalText(op))
			if note := SoleOwnerNote(command.Context(), client, op); note != "" {
				WriteLine(f.Streams.ErrOut, note)
			}
			WriteRunAddress(command.Context(), f, client, op.ID)
		}
	}

	return clierr.Reported(clierr.ExitApprovalPending)
}
