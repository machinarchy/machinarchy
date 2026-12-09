package commands

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newAssignmentPauseCommand(f *cli.Factory) *cobra.Command {
	var from, until, host, reason string
	command := &cobra.Command{
		Use:   "pause NAME --until TIME --reason TEXT [--from TIME | --host HOST]",
		Short: "Stop enforcing an assignment for a while (suppression or maintenance window)",
		Long: "While a pause holds, the server still checks drift and reports it but applies nothing. Without --from it is a\n" +
			"suppression that starts now and lasts at most 30 days; --host limits it to one host. With --from it is a\n" +
			"maintenance window for the whole assignment, at most 7 days long, starting within a year. Times are RFC 3339,\n" +
			"for example 2027-01-15T22:00:00Z. The reason is audited. End a pause early with `assignments resume`.",
		Example: "  machinarchy assignments pause web-motd --until 2027-01-15T06:00:00Z --reason \"kernel upgrade\"\n" +
			"  machinarchy assignments pause web-motd --from 2027-01-15T22:00:00Z --until 2027-01-16T02:00:00Z --reason \"DB maintenance\"\n" +
			"  machinarchy assignments pause web-motd --host web-01 --until 2027-01-15T06:00:00Z --reason \"debugging\"",
		Args: cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if until == "" || strings.TrimSpace(reason) == "" {
				return clierr.Usagef("--until and --reason are required")
			}
			end, err := time.Parse(time.RFC3339, until)
			if err != nil {
				return clierr.Usagef("--until needs an RFC 3339 time, for example 2027-01-15T06:00:00Z")
			}
			spec := api.ConfigPauseSpec{Kind: "suppression", EndsAt: end, Reason: reason}
			if from != "" {
				start, err := time.Parse(time.RFC3339, from)
				if err != nil {
					return clierr.Usagef("--from needs an RFC 3339 time, for example 2027-01-15T22:00:00Z")
				}
				if host != "" {
					return clierr.Usagef("a maintenance window covers the whole assignment; drop --host or --from")
				}
				spec.Kind, spec.StartsAt = "window", &start
			}
			client, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), configurations, args[0])
			if err != nil {
				return err
			}
			if host != "" {
				h, err := findHost(command.Context(), f, client, host)
				if err != nil {
					return err
				}
				spec.HostID = h.Metadata.ID
			}
			pause, err := configurations.PauseConfigEnforcement(command.Context(), a.ID, spec)
			if err != nil {
				return configurationError("pause enforcement", err)
			}
			writeLine(command.OutOrStdout(), fmt.Sprintf("%s of %s from %s until %s (ID %s)", pauseKind(pause.Kind), sanitize.Line(a.Name),
				scheduleTime(pause.StartsAt), scheduleTime(pause.EndsAt), sanitize.Line(pause.ID)))

			return nil
		},
	}
	flags := command.Flags()
	flags.StringVar(&until, "until", "", "When the pause ends (RFC 3339, required)")
	flags.StringVar(&from, "from", "", "Start of a maintenance window (RFC 3339); without it the pause starts now")
	flags.StringVar(&host, "host", "", "Suppress one host only")
	flags.StringVar(&reason, "reason", "", "Why (required; audited)")

	return command
}

func newAssignmentResumeCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "resume NAME PAUSE-ID",
		Short:   "End a maintenance window or suppression early",
		Example: "  machinarchy assignments drift web-motd\n  machinarchy assignments resume web-motd 0b5f0c1e-...",
		Args:    cobra.ExactArgs(2),
		RunE: func(command *cobra.Command, args []string) error {
			_, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), configurations, args[0])
			if err != nil {
				return err
			}
			if err := configurations.ResumeConfigEnforcement(command.Context(), a.ID, args[1]); err != nil {
				return configurationError("resume enforcement", err)
			}
			writeLine(command.OutOrStdout(), "Ended the pause of "+sanitize.Line(a.Name))

			return nil
		},
	}
}

// pauseKind names a pause for people; a kind a newer server sends is shown as it is.
func pauseKind(kind string) string {
	switch kind {
	case "window":
		return "Maintenance window"
	case "suppression":
		return "Suppression"
	}

	return "Pause (" + sanitize.Line(kind) + ")"
}
