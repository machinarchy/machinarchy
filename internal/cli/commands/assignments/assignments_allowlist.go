package assignments

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

const (
	allowListFile = "/etc/machinarchy/executor/allow"
	// maxAllowListHosts bounds the hosts named in the note.
	maxAllowListHosts = 10

	// What a host answers when its list names nothing of a task, or not an
	// item of it.
	taskNotAllowed    = "task_not_allowed_on_host"
	itemNotAllowedErr = "not_allowed"
)

func newAssignmentAllowListCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "allow-list NAME",
		Short: "Print what the hosts of an assignment must allow",
		Long: "A host changes nothing that its own list, " + allowListFile + ", does not name. This prints the lines the\n" +
			"assignment needs there: one for each item it may check (config.observe) and change (config.apply). hosts prepare\n" +
			"--for NAME adds them to SSH hosts; on a host with the agent add them as root by hand. Without the config.apply lines a host can be checked but not changed.\n" +
			"Run it again after the assignment moves to another revision. Nothing is sent to a host.",
		Example: "  machinarchy assignments allow-list web-motd\n  machinarchy assignments allow-list web-motd -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			_, configurations, err := shared.ConfigurationClient(command, f)
			if err != nil {
				return err
			}
			a, err := findAssignment(command.Context(), configurations, args[0])
			if err != nil {
				return err
			}
			list, err := configurations.GetConfigAllowList(command.Context(), a.ID)
			var apiErr *api.Error
			if errors.As(err, &apiErr) && apiErr.ExitCode() == clierr.ExitNotFound {
				return clierr.Newf(clierr.ExitNotFound, "machinarchy assignments show "+a.Name,
					"an older server cannot say what the hosts must allow")
			}
			if err != nil {
				return fmt.Errorf("read the allow list: %w", err)
			}
			if printer.Format() != output.FormatTable {
				return printer.Document(list)
			}
			if !f.Config().Quiet() {
				writeAllowListNotes(command.ErrOrStderr(), list)
			}
			for _, line := range list.Lines {
				shared.WriteLine(command.OutOrStdout(), sanitize.Line(line))
			}

			return nil
		},
	}
}

// writeAllowListNotes says what to do with the lines. It is guidance, so it
// goes to stderr and the lines can be piped.
func writeAllowListNotes(out io.Writer, list *api.ConfigAllowList) {
	names := make([]string, len(list.Hosts))
	for i, host := range list.Hosts {
		names[i] = host.Name
	}
	hosts := "no hosts now"
	switch len(names) {
	case 0:
	case 1:
		hosts = "1 host: " + shared.Summarize(names, 1)
	default:
		hosts = fmt.Sprintf("%d hosts: %s", len(names), shared.Summarize(names, maxAllowListHosts))
	}
	shared.WriteLine(out, fmt.Sprintf("Assignment %s, revision %d, matches %s.", sanitize.Line(list.Name), list.Revision, hosts))
	if len(list.UsersWithUnknownGroups) > 0 {
		shared.WriteLine(out, fmt.Sprintf("A host may have to take other groups away from %s. Each of those groups needs one more line: config.apply group NAME.",
			shared.Summarize(list.UsersWithUnknownGroups, maxAllowListHosts)))
	}
	shared.WriteLine(out, "An owner adds them to SSH hosts with: machinarchy hosts prepare --for "+sanitize.Line(list.Name)+" --access ENTRY")
	if slices.ContainsFunc(list.Hosts, func(host api.ConfigAllowListHost) bool { return host.Agent }) {
		shared.WriteLine(out, "For hosts with the agent the same command prints one to paste there; if all have it, leave --access out.")
	}
	shared.WriteLine(out, "Or add these lines as root to "+allowListFile+" on each host:")
	shared.WriteLine(out, "")
}

func itemNotAllowed(err *api.ConfigItemError) bool {
	return err != nil && err.Class == itemNotAllowedErr
}

// writeAllowListHint names the command that says what a refusing host lacks.
// A host refuses some items whatever its list says, so it promises no more.
func writeAllowListHint(out io.Writer, refused bool, assignment string) {
	if refused {
		shared.WriteLine(out, "Some hosts do not allow all of this. An owner adds the lines an SSH host lacks with: machinarchy hosts prepare --for "+sanitize.Line(assignment)+" --access ENTRY")
		shared.WriteLine(out, "To add them by hand instead: machinarchy assignments allow-list "+sanitize.Line(assignment))
	}
}

// writeAgentLines prints the lines for the refusing hosts that have the agent:
// nothing here can change them. A list that cannot be read says nothing,
// and the command above it still names the way.
func writeAgentLines(ctx context.Context, configurations api.ConfigurationClient, out io.Writer, assignment string, refused []string) {
	if len(refused) == 0 {
		return
	}
	list, err := configurations.GetConfigAllowList(ctx, assignment)
	if err != nil || list == nil {
		return
	}
	var agents []string
	for _, host := range list.Hosts {
		if host.Agent && slices.Contains(refused, host.HostID) {
			agents = append(agents, host.Name)
		}
	}
	shared.WriteAgentLines(out, agents, "machinarchy hosts prepare --for "+shared.ShellQuote(sanitize.Line(assignment)), list.Lines)
}
