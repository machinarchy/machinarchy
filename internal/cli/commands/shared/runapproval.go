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

// pendingApprovalText says that a run waits and what an owner does about it.
func PendingApprovalText(op *api.Operation) string {
	short := ShortRunID(op.ID)
	text := fmt.Sprintf("Run %s waits for approval and has not started. An owner other than the person who started it decides:  machinarchy run %s --approve  (or --reject).", short, short)
	if op.Status.Approval != nil {
		text += " It is cancelled at " + op.Status.Approval.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC") + " if nobody decides."
	}

	return text
}

// SoleOwnerNote warns when nobody can decide a held run: only an owner other
// than the person who started it may, and the workspace has one owner. Only an
// owner signed in with a password can list members, so a refusal or a client
// without the call says nothing; the note is a hint, never an error.
func SoleOwnerNote(ctx context.Context, client api.Client) string {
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

	return "Warning: this workspace has one owner, and the person who started a run cannot approve it, so it will be cancelled when the time runs out. Add a second owner:  machinarchy members"
}

// reportPendingApproval ends `run` for a run the server accepted but holds for
// approval: nothing ran, so it is not a success, and the exit code says so.
func reportPendingApproval(command *cobra.Command, f *cli.Factory, client api.Client, op *api.Operation, quiet bool) error {
	if quiet {
		WriteLine(command.OutOrStdout(), op.ID) // a script keeps the ID to approve later
	} else {
		if printer, err := f.Printer(command.OutOrStdout(), output.FormatTable); err == nil && printer.Format() != output.FormatTable {
			if err := printer.Document(op); err != nil {
				return err
			}
		} else {
			WriteLine(f.Streams.ErrOut, PendingApprovalText(op))
			if note := SoleOwnerNote(command.Context(), client); note != "" {
				WriteLine(f.Streams.ErrOut, note)
			}
			WriteRunAddress(command.Context(), f, client, op.ID)
		}
	}

	return clierr.Reported(clierr.ExitApprovalPending)
}
