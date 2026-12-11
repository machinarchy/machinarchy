package compliance

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// NewComplianceCommand shows the built-in baseline packs and reports on them
// (ADR-093).
func NewComplianceCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:     "compliance",
		Short:   "Use built-in security baselines",
		Example: "  machinarchy compliance packs\n  machinarchy compliance packs show debian-base\n  machinarchy compliance report debian-base",
	}
	command.AddCommand(newCompliancePacksCommand(f), newComplianceReportCommand(f))

	return command
}

func newCompliancePacksCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
		Use:   "packs",
		Short: "List the built-in baseline packs",
		Long: "A baseline pack is a list of recommended checks, each made of ordinary configuration items.\n" +
			"The checks are optional: delete those you do not want from the document. Nothing is assigned or\n" +
			"changed until you publish it, assign it and apply a plan.",
		Example: "  machinarchy compliance packs\n  machinarchy compliance packs show debian-base",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			packs, err := compliancePacks(command, f)
			if err != nil {
				return err
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(packs)
			}
			if f.Config().Quiet() {
				names := make([]string, len(packs))
				for i, pack := range packs {
					names[i] = sanitize.Line(pack.Name)
				}

				return printer.IDs(names)
			}
			rows := make([][]string, len(packs))
			for i, pack := range packs {
				rows[i] = []string{sanitize.Line(pack.Name), fmt.Sprint(len(pack.Checks)), sanitize.Line(pack.Title)}
			}

			return printer.Table([]string{"NAME", "CHECKS", "TITLE"}, rows)
		},
	}
	command.AddCommand(newCompliancePacksShowCommand(f))

	return command
}

func compliancePacks(command *cobra.Command, f *cli.Factory) ([]api.CompliancePack, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}
	compliance, ok := client.(api.ComplianceClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot read baseline packs")
	}
	packs, err := compliance.ListCompliancePacks(command.Context())
	if shared.NotFound(err) {
		return nil, clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no baseline packs (it may predate them)")
	}
	if err != nil {
		return nil, fmt.Errorf("list baseline packs: %w", err)
	}

	return packs, nil
}

func newCompliancePacksShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "show NAME",
		Short: "Print a baseline pack as a configuration document",
		Long: "Prints the document to publish with \"machinarchy configs create\". Warnings go to standard error,\n" +
			"so they are seen even when the document is saved to a file.",
		Example: "  machinarchy compliance packs show debian-base\n  machinarchy compliance packs show debian-ssh -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			packs, err := compliancePacks(command, f)
			if err != nil {
				return err
			}
			i := slices.IndexFunc(packs, func(p api.CompliancePack) bool { return p.Name == args[0] })
			if i < 0 {
				return clierr.Detailed(clierr.ExitNotFound,
					fmt.Errorf("there is no baseline pack called %q", sanitize.Line(args[0])), "", "machinarchy compliance packs")
			}
			pack := packs[i]
			if printer.Format() != output.FormatTable {
				return printer.Document(pack)
			}
			for _, warning := range pack.Warnings {
				shared.WriteLine(command.ErrOrStderr(), "Warning: "+sanitize.Line(warning))
			}
			// Line by line, so the server cannot send terminal controls.
			for line := range strings.Lines(pack.Document) {
				if _, err := io.WriteString(command.OutOrStdout(), sanitize.Line(strings.TrimSuffix(line, "\n"))+"\n"); err != nil {
					return err
				}
			}

			return nil
		},
	}
}
