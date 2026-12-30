package shared

import (
	"context"
	"errors"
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
		text += " It is cancelled at " + LocalTime(op.Status.Approval.ExpiresAt) + " if nobody decides."
	}

	return text
}

// SoleOwner says whether the workspace has exactly one owner. Only an owner
// signed in with a password can list members, so a refusal or a client without
// the call says no; the server judges it either way. It chooses words only:
// what asks for less when the answer is no uses CountOwners.
func SoleOwner(ctx context.Context, client api.Client) bool {
	owners, err := CountOwners(ctx, client)

	return err == nil && owners == 1
}

// CountOwners counts the owners in the list of members. It fails when the list
// cannot be read, so the number is not known.
func CountOwners(ctx context.Context, client api.Client) (int, error) {
	members, ok := client.(interface {
		ListMembers(ctx context.Context) ([]api.Member, error)
	})
	if !ok {
		return 0, errors.New("this client cannot list members")
	}
	list, err := members.ListMembers(ctx)
	if err != nil {
		return 0, fmt.Errorf("list members: %w", err)
	}
	owners := 0
	for _, member := range list {
		if member.Role == "owner" {
			owners++
		}
	}

	return owners, nil
}

// SoleOwnerNote says what the only owner does about a held run: nobody else can
// approve it, so they confirm it. It is a hint, never an error.
func SoleOwnerNote(ctx context.Context, client api.Client) string {
	if !SoleOwner(ctx, client) {
		return ""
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
			if note := SoleOwnerNote(command.Context(), client); note != "" {
				WriteLine(f.Streams.ErrOut, note)
			}
			WriteRunAddress(command.Context(), f, client, op.ID)
		}
	}

	return clierr.Reported(clierr.ExitApprovalPending)
}
