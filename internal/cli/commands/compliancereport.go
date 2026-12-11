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

// complianceResult shows a result. One a newer server sends is unknown, never
// a pass.
func complianceResult(result string) string {
	switch result {
	case "pass", "fail":
		return result
	}

	return "unknown"
}

func newComplianceReportCommand(f *cli.Factory) *cobra.Command {
	var environment, host string
	command := &cobra.Command{
		Use:   "report PACK",
		Short: "Show which hosts pass the checks of a baseline pack",
		Long: "Reports pass, fail or unknown for each check on each host, from the latest drift checks of the assignments\n" +
			"that hold the pack's items. Reading it changes nothing and contacts no host. A pass means the items were\n" +
			"observed as declared, not that the host is secure. The checks are optional; unknown with reason\n" +
			"not_assigned only says that nothing asks for the check on that host.\n\n" +
			"--host also shows the evidence behind each item. Exit code: 0 whatever the results; use -o json to act on them.",
		Example: "  machinarchy compliance report debian-base\n  machinarchy compliance report debian-base --environment production\n  machinarchy compliance report debian-ssh --host web-1",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			if environment != "" && host != "" {
				return clierr.Usagef("give --environment or --host, not both")
			}
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			compliance, ok := client.(api.ComplianceClient)
			if !ok {
				return clierr.Newf(clierr.ExitFailure, "", "this client cannot read compliance reports")
			}
			query := api.ComplianceQuery{Pack: args[0]}
			if host != "" {
				found, err := findHost(command.Context(), f, client, host)
				if err != nil {
					return err
				}
				query.HostID = found.Metadata.ID
			} else {
				if environment == "" {
					environment = f.Config().Environment()
				}
				if query.EnvironmentID, err = resolveEnvironment(command.Context(), client, environment); err != nil {
					return err
				}
			}
			report, err := complianceReport(command, compliance, query)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(report)
			}

			return printComplianceReport(command, printer, report, host != "")
		},
	}
	command.Flags().StringVar(&environment, "environment", "", "only the hosts of this environment (name or ID)")
	command.Flags().StringVar(&host, "host", "", "only this host (name or ID), with the evidence")

	return command
}

// complianceReport reads every page. The counts of each cover all hosts.
func complianceReport(command *cobra.Command, client api.ComplianceClient, query api.ComplianceQuery) (api.ComplianceReport, error) {
	var report api.ComplianceReport
	for range maxListPages {
		page, err := client.GetComplianceReport(command.Context(), query)
		if notFound(err) {
			return report, clierr.Detailed(clierr.ExitNotFound,
				fmt.Errorf("read compliance report: %w", err), "an older server has no compliance report", "machinarchy compliance packs")
		}
		if err != nil {
			return report, fmt.Errorf("read compliance report: %w", err)
		}
		report.Hosts = append(report.Hosts, page.Hosts...)
		hosts := report.Hosts
		// A report is incomplete if any of its pages was.
		if report.Incomplete {
			page.Incomplete, page.IncompleteReasons = true, report.IncompleteReasons
		}
		next := page.NextCursor
		report = page
		report.Hosts, report.NextCursor = hosts, ""
		if next == "" || next == query.Cursor {
			return report, nil
		}
		query.Cursor = next
	}

	return report, clierr.Usagef("the report has more than %d pages; narrow it with --environment", maxListPages)
}

//nolint:gocognit // predates the limit; split when next reworked
func printComplianceReport(command *cobra.Command, printer *output.Printer, report api.ComplianceReport, evidence bool) error {
	out := command.OutOrStdout()
	if report.Incomplete {
		writeLine(out, "Incomplete, so no check passes: "+sanitize.Line(strings.Join(report.IncompleteReasons, "; ")))
	}
	if len(report.Hosts) == 0 {
		writeLine(out, "No hosts.")
		return nil
	}
	var counts, rows, items [][]string
	for _, environment := range report.Environments {
		for _, check := range environment.Checks {
			counts = append(counts, []string{valueOrDash(sanitize.Line(environment.Name)), sanitize.Line(check.CheckID),
				fmt.Sprint(check.Pass), fmt.Sprint(check.Fail), fmt.Sprint(check.Unknown)})
		}
	}
	var limits []string
	said := map[string]bool{}
	for _, host := range report.Hosts {
		for _, check := range host.Checks {
			id := sanitize.Line(check.CheckID)
			rows = append(rows, []string{sanitize.Line(host.Name), id, complianceResult(check.Result), valueOrDash(sanitize.Line(check.Reason))})
			if !said[id] {
				said[id] = true
				limits = append(limits, fmt.Sprintf("%s does not prove %s.", id, sanitize.Line(check.DoesNotProve)))
			}
			for _, item := range check.Items {
				observed := "-"
				if item.ObservedAt != nil {
					observed = scheduleTime(*item.ObservedAt)
				}
				status := sanitize.Line(item.Status)
				if item.Reason != "" {
					status = sanitize.Line(item.Reason)
				}
				if item.ErrorClass != "" {
					status += " (" + sanitize.Line(item.ErrorClass) + ")"
				}
				items = append(items, []string{id, sanitize.Line(item.ItemID), status, valueOrDash(sanitize.Line(item.AssignmentName)),
					valueOrDash(sanitize.Line(item.PlanID)), observed})
			}
		}
	}
	if err := printer.Table([]string{"ENVIRONMENT", "CHECK", "PASS", "FAIL", "UNKNOWN"}, counts); err != nil {
		return err
	}
	writeLine(out, "")
	if err := printer.Table([]string{"HOST", "CHECK", "RESULT", "REASON"}, rows); err != nil {
		return err
	}
	if evidence {
		writeLine(out, "")
		if err := printer.Table([]string{"CHECK", "ITEM", "OBSERVED", "ASSIGNMENT", "PLAN", "AT"}, items); err != nil {
			return err
		}
	}
	writeLine(out, "")
	for _, limit := range limits {
		writeLine(out, limit)
	}
	writeLine(out, "The checks are optional. This report changes nothing.")

	return nil
}
