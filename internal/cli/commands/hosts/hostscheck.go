package hosts

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newHostsCheckCommand(f *cli.Factory) *cobra.Command {
	var (
		selector string
		all      bool
	)
	command := &cobra.Command{
		Use:   "check NAME...",
		Short: "Test the SSH connection to hosts now",
		Long: "Asks the server to connect to the host now and verify the address policy, the trusted SSH host key and the sign-in.\n" +
			"It runs no command, trusts no key and changes nothing; a changed or unknown key fails closed.\n" +
			"Give several names, --tagged or --all to get one line per host, those not ready first.\n" +
			"Exit code 0 when every checked host is ready, 1 when one is not.",
		Example: "  machinarchy hosts check web-01\n  machinarchy hosts check web-01 web-02\n" +
			"  machinarchy hosts check --all",
		Args: func(command *cobra.Command, args []string) error {
			tagged := command.Flags().Changed("tagged")
			switch {
			case tagged && strings.TrimSpace(selector) == "":
				return clierr.Usagef("--tagged needs tags, for example tier=web")
			case all && (tagged || len(args) > 0), tagged && len(args) > 0:
				return clierr.Usagef("give host names, --tagged or --all, not several of them")
			case !all && !tagged && len(args) == 0:
				return clierr.Usagef("give host names, --tagged TAGS or --all")
			}

			return nil
		},
		RunE: func(command *cobra.Command, args []string) error {
			if len(args) != 1 {
				return checkManyHosts(command, f, args, selector)
			}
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
			check, err := client.CheckHost(command.Context(), host.Metadata.ID)
			if err != nil {
				return fmt.Errorf("check host: %w", err)
			}
			if printer.Format() != output.FormatTable {
				if err := printer.Document(check); err != nil {
					return err
				}
			} else if err := printCheck(command, host.Metadata.Name, check); err != nil {
				return err
			}
			if check.Ready {
				return nil
			}

			return clierr.Detailed(clierr.ExitFailure,
				fmt.Errorf("%s is not ready: %s", sanitize.Line(host.Metadata.Name), sanitize.Line(check.Reason)),
				"", checkNextStep(host.Metadata.Name, check.Reason))
		},
	}
	command.Flags().StringVarP(&selector, "tagged", "l", "", "Check the hosts with these tags, for example tier=web")
	cli.CompleteFlag(command, "tagged", shared.CompleteTags(f))
	command.Flags().BoolVar(&all, "all", false, "Check every host (of the active env, if one is set)")

	return command
}

func printCheck(command *cobra.Command, name string, check *api.HostCheck) error {
	out := command.OutOrStdout()
	state := "ready"
	if !check.Ready {
		state = "not ready"
	}
	if _, err := fmt.Fprintf(out, "%s: %s (%s)\n", sanitize.Line(name), state, sanitize.Line(check.Reason)); err != nil {
		return err
	}
	if check.Message != "" {
		if _, err := fmt.Fprintf(out, "  %s\n", sanitize.Line(check.Message)); err != nil {
			return err
		}
	}
	// The command follows as the next step of the error.
	for _, line := range (*group.Explanation)(check.Explanation).Text() {
		if _, err := fmt.Fprintf(out, "  %s\n", line); err != nil {
			return err
		}
	}

	return nil
}

// checkNextStep names the command that deals with the reason, never one that
// trusts a key for the person.
func checkNextStep(name, reason string) string {
	switch reason {
	case "HostKeyChanged":
		return "check the new key out of band, then: machinarchy hosts trust " + name + " --replace"
	case "HostKeyPendingApproval", "HostKeyNotTrusted", "HostKeyRejected":
		return "machinarchy hosts trust " + name
	default:
		return "machinarchy hosts show " + name
	}
}
