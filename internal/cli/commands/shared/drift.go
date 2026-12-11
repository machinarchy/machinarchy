package shared

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// driftClass explains what a class of the drift API says. A class a newer
// server sends is shown as unknown, never as compliant.
func DriftClass(state string) string {
	switch state {
	case "compliant", "drift", "error", "acknowledged", "checking", "unknown":
		return state
	}

	return "unknown"
}

func DriftSummary(state string) string {
	switch DriftClass(state) {
	case "compliant":
		return "every observed item matches"
	case "drift":
		return "a host differs from the assignment"
	case "error":
		return "the check could not observe; it is tried again at the next check"
	case "acknowledged":
		return "the assignment changed after the check; the next check replaces it"
	case "checking":
		return "a check is running"
	}

	return "no result"
}

// localState says where agent-local convergence stands on a host.
func LocalState(local api.ConfigLocalHost) string {
	switch {
	case local.CatalogSuspended:
		return "suspended by the agent"
	case local.NotConverging:
		return "not converging locally"
	}

	return sanitize.Line(local.Delivery)
}

//nolint:gocognit // predates the limit; split when next reworked
func NewAssignmentDriftCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "drift NAME",
		Short: "Show what the periodic drift check of an assignment found",
		Long: "The Control Manager observes every assignment on its own, without changing a host. This shows the latest check, the\n" +
			"class of each host (compliant, drift, error, acknowledged, checking) and the recent checks.\n\n" +
			"Exit code: 0 whatever the check found; read the state, or use -o json.",
		Example: "  machinarchy assignments drift web-motd\n  machinarchy assignments drift web-motd -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if !target.GroupRef(args[0]) {
				return clierr.Usagef("%q is not an assignment name or ID", sanitize.Line(args[0]))
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, configurations, err := ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			drift, err := configurations.GetConfigAssignmentDrift(command.Context(), args[0])
			if err != nil {
				return fmt.Errorf("read drift: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(drift)
			}
			out := command.OutOrStdout()
			state := DriftClass(drift.State)
			WriteLine(out, fmt.Sprintf("%s: %s (%s)", sanitize.Line(drift.Name), state, DriftSummary(state)))
			if drift.CheckedAt != nil {
				WriteLine(out, fmt.Sprintf("Checked %s, assignment version %d (now %d)", ScheduleTime(*drift.CheckedAt), drift.CheckedVersion, drift.AssignmentVersion))
			}
			if drift.Message != "" {
				WriteLine(out, sanitize.Line(drift.Message))
			}
			rows := make([][]string, 0, len(drift.Hosts))
			for _, host := range drift.Hosts {
				rows = append(rows, []string{sanitize.Line(host.Name), DriftClass(host.State), ValueOrDash(sanitize.Line(host.ErrorClass)),
					ValueOrDash(sanitize.Line(strings.Join(host.DriftedItems, ", ")))})
			}
			if len(rows) > 0 {
				if err := printer.Table([]string{"HOST", "STATE", "ERROR", "DRIFTED ITEMS"}, rows); err != nil {
					return err
				}
			}
			hostNames := map[string]string{}
			for _, host := range drift.Hosts {
				hostNames[host.HostID] = host.Name
			}
			if len(drift.Local) > 0 {
				local := make([][]string, 0, len(drift.Local))
				for _, host := range drift.Local {
					name := hostNames[host.HostID]
					if name == "" {
						name = host.HostID
					}
					lastRun := "-"
					if host.LastRunAt != nil {
						lastRun = ScheduleTime(*host.LastRunAt) + " " + sanitize.Line(host.LastRunStatus)
					}
					local = append(local, []string{sanitize.Line(name), LocalState(host), lastRun,
						ValueOrDash(sanitize.Line(strings.Join(host.ChangedItems, ", "))),
						ValueOrDash(sanitize.Line(strings.Join(host.FailedItems, ", "))), ScheduleTime(host.ExpiresAt)})
				}
				WriteLine(out, "")
				WriteLine(out, "Agent-local convergence:")
				if err := printer.Table([]string{"HOST", "CATALOG", "LAST LOCAL RUN", "CHANGED", "FAILED", "EXPIRES"}, local); err != nil {
					return err
				}
			}
			if len(drift.Suspended) > 0 {
				WriteLine(out, "")
				WriteLine(out, "Enforcement suspended:")
				suspended := make([][]string, 0, len(drift.Suspended))
				for _, item := range drift.Suspended {
					name := hostNames[item.HostID]
					if name == "" {
						name = item.HostID
					}
					suspended = append(suspended, []string{sanitize.Line(name), sanitize.Line(item.ItemID), ScheduleTime(item.Since), sanitize.Line(item.Reason)})
				}
				if err := printer.Table([]string{"HOST", "ITEM", "SINCE", "REASON"}, suspended); err != nil {
					return err
				}
			}
			if len(drift.Pauses) > 0 {
				WriteLine(out, "")
				WriteLine(out, "Enforcement paused:")
				pauses := make([][]string, 0, len(drift.Pauses))
				for _, pause := range drift.Pauses {
					pauses = append(pauses, []string{PauseKind(pause.Kind), ScheduleTime(pause.StartsAt), ScheduleTime(pause.EndsAt),
						ValueOrDash(sanitize.Line(pause.HostID)), sanitize.Line(pause.Reason), sanitize.Line(pause.ID)})
				}
				if err := printer.Table([]string{"KIND", "FROM", "UNTIL", "HOST", "REASON", "ID"}, pauses); err != nil {
					return err
				}
			}
			history := make([][]string, 0, len(drift.History))
			for _, check := range drift.History {
				history = append(history, []string{ScheduleTime(check.StartedAt), sanitize.Line(check.Outcome), fmt.Sprint(check.AssignmentVersion),
					ValueOrDash(sanitize.Line(check.Message))})
			}
			if len(history) > 0 {
				WriteLine(out, "")
				if err := printer.Table([]string{"CHECKED", "OUTCOME", "VERSION", "REASON"}, history); err != nil {
					return err
				}
			}

			return nil
		},
	}
}
