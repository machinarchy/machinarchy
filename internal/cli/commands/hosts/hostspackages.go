package hosts

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// hostPackages is the -o document of `hosts packages`; inventory is null when
// none is stored.
type hostPackages struct {
	Inventory *api.HostPackages `json:"inventory" yaml:"inventory"`
}

func newHostsPackagesCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "packages NAME",
		Short: "List the installed packages an agent host last reported",
		Long: "Shows the stored package inventory, collected by `run --do system.packages` or the controller's refresh.\n" +
			"It asks nothing of the host. SSH hosts have no inventory.",
		Example: "  machinarchy hosts packages web-01\n  machinarchy hosts packages web-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			host, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			inventory, err := client.GetHostPackages(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read host packages: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(hostPackages{Inventory: inventory})
			}
			if inventory == nil {
				_, err = fmt.Fprintln(command.OutOrStdout(), "No package inventory is stored for this host.")
				return err
			}
			// The inventory is text the host reported.
			summary := fmt.Sprintf("%d packages (%s), collected %s", len(inventory.Packages), sanitize.Line(inventory.Manager),
				inventory.CollectedAt.Local().Format("2006-01-02 15:04"))
			if inventory.Truncated {
				summary += "\nIncomplete: the host left some installed packages out."
			}
			if _, err := fmt.Fprintln(command.OutOrStdout(), summary); err != nil {
				return err
			}
			rows := make([][]string, 0, len(inventory.Packages))
			for _, p := range inventory.Packages {
				rows = append(rows, []string{sanitize.Line(p.Name), sanitize.Line(p.Version), shared.ValueOrDash(sanitize.Line(p.Architecture))})
			}
			return printer.Table([]string{"NAME", "VERSION", "ARCH"}, rows)
		},
	}
}
