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
	"github.com/machinarchy/machinarchy/internal/cli/target"
)

// driftClass explains what a class of the drift API says. A class a newer
// server sends is shown as unknown, never as compliant.
func driftClass(state string) string {
	switch state {
	case "compliant", "drift", "error", "acknowledged", "checking", "unknown":
		return state
	}

	return "unknown"
}

func driftSummary(state string) string {
	switch driftClass(state) {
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
func localState(local api.ConfigLocalHost) string {
	switch {
	case local.CatalogSuspended:
		return "suspended by the agent"
	case local.NotConverging:
		return "not converging locally"
	}

	return sanitize.Line(local.Delivery)
}

//nolint:gocognit // predates the limit; split when next reworked
func newAssignmentDriftCommand(f *cli.Factory) *cobra.Command {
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
			_, configurations, err := configurationClient(command, f)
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
			state := driftClass(drift.State)
			writeLine(out, fmt.Sprintf("%s: %s (%s)", sanitize.Line(drift.Name), state, driftSummary(state)))
			if drift.CheckedAt != nil {
				writeLine(out, fmt.Sprintf("Checked %s, assignment version %d (now %d)", scheduleTime(*drift.CheckedAt), drift.CheckedVersion, drift.AssignmentVersion))
			}
			if drift.Message != "" {
				writeLine(out, sanitize.Line(drift.Message))
			}
			rows := make([][]string, 0, len(drift.Hosts))
			for _, host := range drift.Hosts {
				rows = append(rows, []string{sanitize.Line(host.Name), driftClass(host.State), valueOrDash(sanitize.Line(host.ErrorClass)),
					valueOrDash(sanitize.Line(strings.Join(host.DriftedItems, ", ")))})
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
						lastRun = scheduleTime(*host.LastRunAt) + " " + sanitize.Line(host.LastRunStatus)
					}
					local = append(local, []string{sanitize.Line(name), localState(host), lastRun,
						valueOrDash(sanitize.Line(strings.Join(host.ChangedItems, ", "))),
						valueOrDash(sanitize.Line(strings.Join(host.FailedItems, ", "))), scheduleTime(host.ExpiresAt)})
				}
				writeLine(out, "")
				writeLine(out, "Agent-local convergence:")
				if err := printer.Table([]string{"HOST", "CATALOG", "LAST LOCAL RUN", "CHANGED", "FAILED", "EXPIRES"}, local); err != nil {
					return err
				}
			}
			if len(drift.Suspended) > 0 {
				writeLine(out, "")
				writeLine(out, "Enforcement suspended:")
				suspended := make([][]string, 0, len(drift.Suspended))
				for _, item := range drift.Suspended {
					name := hostNames[item.HostID]
					if name == "" {
						name = item.HostID
					}
					suspended = append(suspended, []string{sanitize.Line(name), sanitize.Line(item.ItemID), scheduleTime(item.Since), sanitize.Line(item.Reason)})
				}
				if err := printer.Table([]string{"HOST", "ITEM", "SINCE", "REASON"}, suspended); err != nil {
					return err
				}
			}
			if len(drift.Pauses) > 0 {
				writeLine(out, "")
				writeLine(out, "Enforcement paused:")
				pauses := make([][]string, 0, len(drift.Pauses))
				for _, pause := range drift.Pauses {
					pauses = append(pauses, []string{pauseKind(pause.Kind), scheduleTime(pause.StartsAt), scheduleTime(pause.EndsAt),
						valueOrDash(sanitize.Line(pause.HostID)), sanitize.Line(pause.Reason), sanitize.Line(pause.ID)})
				}
				if err := printer.Table([]string{"KIND", "FROM", "UNTIL", "HOST", "REASON", "ID"}, pauses); err != nil {
					return err
				}
			}
			history := make([][]string, 0, len(drift.History))
			for _, check := range drift.History {
				history = append(history, []string{scheduleTime(check.StartedAt), sanitize.Line(check.Outcome), fmt.Sprint(check.AssignmentVersion),
					valueOrDash(sanitize.Line(check.Message))})
			}
			if len(history) > 0 {
				writeLine(out, "")
				if err := printer.Table([]string{"CHECKED", "OUTCOME", "VERSION", "REASON"}, history); err != nil {
					return err
				}
			}

			return nil
		},
	}
}

func newHostsDriftCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "drift NAME",
		Short: "Show what the drift checks of the assignments found on a host",
		Long: "Shows, per assignment that matched the host in its latest check, whether the host is compliant, drifted, could not\n" +
			"be observed, or was checked against an assignment that changed since. It asks nothing of the host.\n\n" +
			"Exit code: 0 whatever the checks found; read the state, or use -o json.",
		Example: "  machinarchy hosts drift web-01\n  machinarchy hosts drift web-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, configurations, err := configurationClient(command, f)
			if err != nil {
				return err
			}
			host, err := findHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			drift, err := configurations.GetHostDrift(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read host drift: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(drift)
			}
			state := driftClass(drift.State)
			if len(drift.Assignments) == 0 {
				writeLine(command.OutOrStdout(), "No drift check has found this host.")

				return nil
			}
			writeLine(command.OutOrStdout(), fmt.Sprintf("%s: %s (%s)", sanitize.Line(host.Metadata.Name), state, driftSummary(state)))
			rows := make([][]string, 0, len(drift.Assignments))
			for _, entry := range drift.Assignments {
				checked := "-"
				if entry.CheckedAt != nil {
					checked = scheduleTime(*entry.CheckedAt)
				}
				rows = append(rows, []string{sanitize.Line(entry.AssignmentName), driftClass(entry.State), valueOrDash(sanitize.Line(entry.ErrorClass)),
					valueOrDash(sanitize.Line(strings.Join(entry.DriftedItems, ", "))), checked})
			}
			if err := printer.Table([]string{"ASSIGNMENT", "STATE", "ERROR", "DRIFTED ITEMS", "CHECKED"}, rows); err != nil {
				return err
			}
			for _, entry := range drift.Assignments {
				if entry.Local != nil && (entry.Local.CatalogSuspended || entry.Local.NotConverging) {
					writeLine(command.OutOrStdout(), fmt.Sprintf("%s: agent-local convergence %s", sanitize.Line(entry.AssignmentName), localState(*entry.Local)))
				}
			}

			return nil
		},
	}
}
