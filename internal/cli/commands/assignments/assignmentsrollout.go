package assignments

import (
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
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

const (
	rolloutPendingApproval = "pending_approval"
	rolloutPaused          = "paused"
	rolloutHostPending     = "pending"
	rolloutHostFailed      = "failed"
)

func newAssignmentRolloutCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "rollout",
		Short: "Watch and control an apply that runs in batches",
		Long: "A rollout changes the hosts of a plan a batch at a time and pauses when too many fail. Start one with\n" +
			"`assignments apply PLAN-ID --batch-size N`. It ends 24 hours after it started, paused or not.",
		Example: "  machinarchy assignments rollout show 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10\n" +
			"  machinarchy assignments rollout resume 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return command.Help() },
	}
	command.AddCommand(
		newRolloutListCommand(f),
		newRolloutCommand(f, "show", "Show the state of a rollout and of each batch", "Changes nothing."),
		newRolloutCommand(f, "pause", "Release no further batch", "Batches already released go on. Needs runs:execute."),
		newRolloutCommand(f, "resume", "Let a paused rollout go on", "The failure count starts again. Needs runs:execute, and the confirmation\nof protected environments (--confirm-env)."),
		newRolloutCommand(f, "abort", "End a rollout", "Batches already released are not cancelled. Needs runs:execute."),
		newRolloutDecisionCommand(f, "approve", "Approve a rollout that waits for approval",
			"A rollout with a canary is approved twice: --stage 1 covers the canary, --stage 2 the other hosts, once\n"+
				"the canary has succeeded. Needs runs:approve, by someone other than whoever started or last resumed it.\n"+
				"The only owner confirms it instead, with a code from their authenticator app."),
		newRolloutDecisionCommand(f, "reject", "Reject a rollout that waits for approval",
			"At --stage 1 nothing was sent; at --stage 2 the canary hosts stay changed. Needs runs:approve, by someone\n"+
				"other than whoever started or last resumed it."),
	)

	return command
}

func newRolloutListCommand(f *cli.Factory) *cobra.Command {
	var state string
	command := &cobra.Command{
		Use:   "list",
		Short: "List rollouts, newest first",
		Long: "List rollouts, newest first. --state pending_approval shows the ones that wait for a decision.\n" +
			"Changes nothing.",
		Example: "  machinarchy assignments rollout list\n" +
			"  machinarchy assignments rollout list --state pending_approval",
		Args: cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error { return listRollouts(command, f, state) },
	}
	command.Flags().StringVar(&state, "state", "", "only this state: pending_approval, running, paused, completed or aborted")
	cli.CompleteFlag(command, "state", cli.CompleteFixed(rolloutPendingApproval, "running", rolloutPaused, "completed", "aborted"))

	return command
}

func listRollouts(command *cobra.Command, f *cli.Factory, state string) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	_, configurations, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	rollouts, err := shared.Collect(func(cursor string) (api.Page[api.ConfigRolloutSummary], error) {
		return configurations.ListConfigRollouts(command.Context(), state, cursor)
	})
	if shared.NotFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server cannot list rollouts (it may predate the list)")
	}
	if err != nil {
		return fmt.Errorf("list rollouts: %w", err)
	}
	if f.Config().Quiet() {
		ids := make([]string, len(rollouts))
		for i, rollout := range rollouts {
			ids[i] = sanitize.Line(rollout.ID)
		}

		return printer.IDs(ids)
	}
	if printer.Format() != output.FormatTable {
		return printer.Document(rollouts)
	}
	if len(rollouts) == 0 {
		shared.WriteLine(command.OutOrStdout(), "No rollouts.")

		return nil
	}
	rows := make([][]string, len(rollouts))
	for i, rollout := range rollouts {
		rows[i] = []string{sanitize.Line(rollout.ID), sanitize.Line(rollout.State), sanitize.Line(rollout.AssignmentID),
			fmt.Sprint(rollout.Hosts), fmt.Sprint(rollout.TotalFailures), shared.LocalTime(rollout.CreatedAt)}
	}

	return printer.Table([]string{"ROLLOUT", "STATE", "ASSIGNMENT", "HOSTS", "FAILED", "CREATED"}, rows)
}

func newRolloutCommand(f *cli.Factory, action, short, long string) *cobra.Command {
	return newStagedRolloutCommand(f, action, short, long, new(int))
}

// newStagedRolloutCommand reads stage when the command runs.
func newStagedRolloutCommand(f *cli.Factory, action, short, long string, stage *int) *cobra.Command {
	return &cobra.Command{
		Use:     action + " ROLLOUT-ID",
		Short:   short,
		Long:    short + ".\n\n" + long,
		Example: "  machinarchy assignments rollout " + action + " 9a1b2c3d-8a4b-4c2f-9d3e-1b7a2c9e4f10",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not a rollout ID", sanitize.Line(args[0]))
			}

			return runRollout(command, f, action, args[0], *stage)
		},
	}
}

// newRolloutDecisionCommand is approve or reject. The stage is never taken from
// the server, so a decision about the canary cannot cover the other hosts.
func newRolloutDecisionCommand(f *cli.Factory, action, short, long string) *cobra.Command {
	stage := new(int)
	command := newStagedRolloutCommand(f, action, short, long, stage)
	command.Flags().IntVar(stage, "stage", 1, "approval stage: 1, or 2 for the hosts after the canary")
	cli.CompleteFlag(command, "stage", cli.CompleteFixed("1", "2"))

	return command
}

func runRollout(command *cobra.Command, f *cli.Factory, action, id string, stage int) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	client, configurations, err := shared.ConfigurationClient(command, f)
	if err != nil {
		return err
	}
	ctx := command.Context()
	rollout, err := configurations.GetConfigRollout(ctx, id)
	if shared.NotFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "", "no rollout %q (a server older than rollouts answers the same)", sanitize.Line(id))
	}
	if err != nil {
		return fmt.Errorf("read rollout: %w", err)
	}
	if action == "resume" && rollout.State == rolloutPaused {
		var ids []string
		for _, host := range rollout.Hosts {
			if host.State == rolloutHostPending {
				ids = append(ids, host.HostID)
			}
		}
		if len(ids) > 0 {
			renv, err := shared.NewRunEnv(ctx, f, client)
			if err != nil {
				return err
			}
			// A host deleted since is not refused here: the server counts it as failed.
			rule := api.TargetRule{Include: ids}
			set, err := client.PreviewTargets(ctx, rule)
			if err != nil {
				return fmt.Errorf("preview the hosts: %w", err)
			}
			showRollout(f.Streams.ErrOut, shared.NewPeople(ctx, f, client), rollout)
			prompt := fmt.Sprintf("Resume the rollout to %d more host(s)?", len(ids))
			if err := shared.ConfirmRun(f, &shared.RunRequest{Rule: rule, Title: "Resume on"}, set, shared.ProtectedEnvsOf(f, renv.Index, set.Hosts), prompt); err != nil {
				return err
			}
		}
	}
	if action != "show" {
		if rollout, err = configurations.ChangeConfigRollout(ctx, id, action, stage); err != nil {
			return fmt.Errorf("%s rollout: %w", action, err)
		}
	}

	return printRollout(command, f, client, printer, rollout)
}

// reportStartedRollout shows a rollout just requested. One that waits for
// approval exits with the code for that.
func reportStartedRollout(command *cobra.Command, f *cli.Factory, client any, configurations api.ConfigurationClient, apply *api.ConfigApply) error {
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if apply.RolloutID == "" {
		return clierr.Newf(clierr.ExitUnavailable, "machinarchy assignments apply "+sanitize.Line(apply.PlanID)+" --status",
			"the server did not answer with a rollout")
	}
	id := sanitize.Line(apply.RolloutID)
	shared.WriteLine(f.Streams.ErrOut, "Rollout "+id+" requested.")
	show := "machinarchy assignments rollout show " + id
	rollout, err := configurations.GetConfigRollout(command.Context(), apply.RolloutID)
	if err != nil {
		shared.WriteLine(f.Streams.ErrOut, "Read it with: "+show)

		return fmt.Errorf("read rollout: %w", err)
	}
	if err := printRollout(command, f, client, printer, rollout); err != nil {
		return err
	}
	if rollout.State == rolloutPendingApproval {
		shared.WriteLine(f.Streams.ErrOut, "The rollout waits for approval; nothing is changed yet. An owner other than the person who requested it decides, or the only owner with a fresh code:")
		shared.WriteLine(f.Streams.ErrOut, "  machinarchy assignments rollout approve "+id)
		if rollout.TwoStages {
			shared.WriteLine(f.Streams.ErrOut, "That approves the canary only. The other hosts need a second approval after it succeeds.")
		}

		return clierr.Reported(clierr.ExitApprovalPending)
	}
	shared.WriteLine(f.Streams.ErrOut, "Follow it with: "+show)

	return nil
}

func printRollout(command *cobra.Command, f *cli.Factory, client any, printer *output.Printer, rollout *api.ConfigRollout) error {
	switch {
	case f.Config().Quiet():
		shared.WriteLine(command.OutOrStdout(), sanitize.Line(rollout.ID))
	case printer.Format() != output.FormatTable:
		return printer.Document(rollout)
	default:
		showRollout(command.OutOrStdout(), shared.NewPeople(command.Context(), f, client), rollout)
	}

	return nil
}

// showRollout prints a rollout for people: every batch, and the hosts that
// failed. Every string from the server is sanitized.
func showRollout(out io.Writer, people *shared.People, r *api.ConfigRollout) {
	shared.WriteLine(out, fmt.Sprintf("Rollout %s: %s", sanitize.Line(r.ID), sanitize.Line(r.State)))
	if r.Reason != "" {
		shared.WriteLine(out, "Reason: "+sanitize.Line(r.Reason))
	}
	shared.WriteLine(out, fmt.Sprintf("Plan %s, %d host(s) a batch, pauses at %d failure(s), ends %s",
		sanitize.Line(r.PlanID), r.BatchSize, r.FailureThreshold, shared.LocalTime(r.ExpiresAt)))
	shared.WriteLine(out, fmt.Sprintf("Batches released: %d of %d. Failed hosts: %d (%d since the last resume).",
		r.ReleasedBatch, len(r.Batches), r.TotalFailures, r.Failures))
	if r.TwoStages {
		shared.WriteLine(out, "Approval stage 1 (canary): "+rolloutApprovalText(people, r.Approval))
		shared.WriteLine(out, "Approval stage 2 (other hosts): "+rolloutApprovalText(people, r.SecondApproval))
		if r.State == rolloutPendingApproval && r.SecondApproval != nil {
			shared.WriteLine(out, "Approve with: machinarchy assignments rollout approve "+sanitize.Line(r.ID)+" --stage 2")
		}
	}
	shared.WriteLine(out, "")
	for _, batch := range r.Batches {
		line := fmt.Sprintf("Batch %d  %s  %d host(s), %d succeeded, %d failed",
			batch.Number, sanitize.Line(batch.State), batch.Hosts, batch.Succeeded, batch.Failed)
		if batch.Number == 1 && r.CanarySize > 0 {
			line += "  (canary)"
		}
		shared.WriteLine(out, line)
		var failed []string
		for _, host := range r.Hosts {
			if host.Batch == batch.Number && host.State == rolloutHostFailed {
				failed = append(failed, sanitize.Line(host.Name)+" ("+sanitize.Line(host.ErrorClass)+")")
			}
		}
		if len(failed) > 0 {
			shared.WriteLine(out, "  failed: "+strings.Join(failed, ", "))
		}
		if batch.Gate != nil {
			showRolloutGate(out, r, batch.Gate)
		}
	}
}

// rolloutApprovalText says where one approval stage is.
func rolloutApprovalText(people *shared.People, approval *api.RolloutApproval) string {
	switch {
	case approval == nil:
		return "not asked yet"
	case approval.Decision == "":
		return "waiting until " + shared.LocalTime(approval.ExpiresAt)
	}

	if approval.Note != "" {
		return people.Name(approval.DecidedByUserID) + ": " + sanitize.Line(approval.Note)
	}

	return sanitize.Line(approval.Decision) + " by " + people.Name(approval.DecidedByUserID)
}

// showRolloutGate prints the health gate after a batch.
func showRolloutGate(out io.Writer, r *api.ConfigRollout, gate *api.RolloutGate) {
	shared.WriteLine(out, "  health gate: "+sanitize.Line(gate.State))
	names := map[string]string{}
	for _, host := range r.Hosts {
		names[host.HostID] = host.Name
	}
	var failed []string
	for _, host := range gate.FailedHosts {
		failed = append(failed, sanitize.Line(names[host.HostID])+" ("+sanitize.Line(host.ErrorClass)+")")
	}
	if len(failed) > 0 {
		shared.WriteLine(out, "  gate failed on: "+strings.Join(failed, ", "))
	}
}

// enforcementReleased says that enforcement acts, and who let it: another owner,
// or the only one.
func enforcementReleased(people *shared.People, e *api.EnforcementStatus) string {
	switch {
	case e.ApprovedBy != 0:
		return "active, approved by " + people.Name(e.ApprovedBy)
	case e.ConfirmedNote != "":
		return "active, " + sanitize.Line(e.ConfirmedNote)
	}

	return "active"
}
