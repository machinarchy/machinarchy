package hosts

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/profile"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// lineIssuer is the part of the client that hands out allow list lines.
type lineIssuer interface {
	IssueHostPermissions(ctx context.Context, input api.HostPermissionInput) (*api.HostPermissions, error)
}

// allowLineShape is what may stand in a command that a person runs as root: a
// task that hosts prepare may add, for one target.
var allowLineShape = regexp.MustCompile(`\A(executor\.probe|system\.facts|config\.(observe|apply) (file|directory|package|service|user|group) \S(.*[^\s/])?)\z`)

// issueLines asks for the lines of hosts with the agent, one set for each host.
// The server records them, unless look is set.
func issueLines(ctx context.Context, client api.Client, hostIDs, assignments, allow []string, look bool) (*api.HostPermissions, error) {
	issuer, ok := client.(lineIssuer)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot ask for the lines of hosts with the agent")
	}
	issued, err := issuer.IssueHostPermissions(ctx, api.HostPermissionInput{HostIDs: hostIDs, Assignments: assignments, Allow: allow, ValidateOnly: look})
	if err != nil {
		return nil, fmt.Errorf("work out what the root service has to allow: %w", err)
	}
	for _, id := range hostIDs {
		if !slices.ContainsFunc(issued.Hosts, func(host api.HostPermission) bool { return host.HostID == id }) {
			return nil, clierr.Newf(clierr.ExitFailure, "", "the server named no lines for host %s", sanitize.Line(id))
		}
	}
	for _, host := range issued.Hosts {
		for _, line := range host.Lines {
			if sanitize.Visible(line.Line) != line.Line || !allowLineShape.MatchString(line.Line) {
				return nil, clierr.Newf(clierr.ExitFailure, "", "the server named a line that no command is made of: %q", sanitize.Visible(line.Line))
			}
		}
	}
	return issued, nil
}

func lineTexts(lines []api.AllowLine) []string {
	texts := make([]string, len(lines))
	for i, line := range lines {
		texts[i] = line.Line
	}
	return texts
}

// writeLineNotes says what the lines after --allow mean.
func writeLineNotes(out io.Writer, issued *api.HostPermissions) {
	shared.WriteLine(out, "Each --allow is one thing that Machinarchy may from then on look at or change as root there, also with other content than today. The script shows the whole list at its end.")
	var root []string
	for _, host := range issued.Hosts {
		for _, line := range host.Lines {
			if line.Root && !slices.Contains(root, line.Line) {
				root = append(root, line.Line)
			}
		}
	}
	if len(root) > 0 {
		shared.WriteLine(out, "Careful, these amount to root:")
		for _, line := range root {
			shared.WriteLine(out, "  "+line)
		}
	}
	if len(issued.UsersWithUnknownGroups) > 0 {
		shared.WriteLine(out, fmt.Sprintf("A host may have to take other groups away from %s. Each of those groups needs one more line: machinarchy hosts prepare NAME --for ASSIGNMENT --allow 'config.apply group NAME'.",
			shared.Summarize(issued.UsersWithUnknownGroups, maxPrepareHosts)))
	}
}

// readAssignments refuses an assignment that is not there before a host is made.
func readAssignments(ctx context.Context, client api.Client, assignments []string) ([]*api.ConfigAllowList, error) {
	configurations, ok := client.(api.ConfigurationClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with configurations")
	}
	lists := make([]*api.ConfigAllowList, 0, len(assignments))
	for _, name := range assignments {
		list, err := configurations.GetConfigAllowList(ctx, name)
		if err != nil {
			return nil, fmt.Errorf("read what assignment %s needs: %w", sanitize.Line(name), err)
		}
		lists = append(lists, list)
	}
	return lists, nil
}

// prepareSplit is which hosts are prepared how: those with SSH by a run, those
// with the agent by a command that root pastes there.
type prepareSplit struct {
	ssh, agents []string
	// The assignments of each side; one that matches no host is left where the
	// server refuses it.
	sshAssignments, agentAssignments []string
	// unmatched are named hosts that none of the assignments matches.
	unmatched []string
	lists     []*api.ConfigAllowList
}

// splitHosts sorts the hosts that the assignments match, or only those of named.
func splitHosts(lists []*api.ConfigAllowList, assignments, named []string) prepareSplit {
	split := prepareSplit{lists: lists}
	add := func(to *[]string, id string) {
		if !slices.Contains(*to, id) {
			*to = append(*to, id)
		}
	}
	var unmatched []string
	for i, list := range lists {
		ssh, agent := false, false
		for _, host := range list.Hosts {
			switch {
			case named != nil && !slices.Contains(named, host.HostID):
			case host.Agent:
				agent = true
				add(&split.agents, host.HostID)
			default:
				ssh = true
				add(&split.ssh, host.HostID)
			}
		}
		if ssh {
			split.sshAssignments = append(split.sshAssignments, assignments[i])
		}
		if agent {
			split.agentAssignments = append(split.agentAssignments, assignments[i])
		}
		if !ssh && !agent {
			unmatched = append(unmatched, assignments[i])
		}
	}
	if len(split.ssh) > 0 || len(split.agents) == 0 {
		split.sshAssignments = append(split.sshAssignments, unmatched...)
	} else {
		split.agentAssignments = append(split.agentAssignments, unmatched...)
	}
	for _, id := range named {
		if !slices.Contains(split.agents, id) && !slices.Contains(split.ssh, id) {
			split.unmatched = append(split.unmatched, id)
		}
	}
	return split
}

// agentLines is one command and the hosts it is for, with -o json|yaml.
type agentLines struct {
	Hosts          []string        `json:"hosts" yaml:"hosts"`
	Lines          []api.AllowLine `json:"lines" yaml:"lines"`
	InstallCommand string          `json:"installCommand,omitempty" yaml:"installCommand,omitempty"`
}

// prepareAgents prints, for each set of lines, the command that adds them on the
// hosts with the agent. Beside a run for other hosts it goes to standard error.
func prepareAgents(command *cobra.Command, f *cli.Factory, client api.Client, split prepareSplit, allow []string, beside bool) error {
	ctx, out := command.Context(), command.ErrOrStderr()
	installer, target, err := serverInstaller(ctx, f, client)
	if err != nil {
		return err
	}
	if installer == nil {
		// An older server, or one that hands out no installer.
		for _, list := range split.lists {
			var names []string
			for _, host := range list.Hosts {
				if slices.Contains(split.agents, host.HostID) {
					names = append(names, host.Name)
				}
			}
			shared.WriteAgentLines(out, names, "", append(slices.Clone(list.Lines), allow...))
		}
		if beside {
			return nil
		}
		return clierr.Newf(clierr.ExitFailure, "", "this server hands out no installer, so the lines are added by hand")
	}
	issued, err := issueLines(ctx, client, split.agents, split.agentAssignments, allow, f.DryRun())
	if err != nil {
		return err
	}
	var sets []agentLines
	for _, host := range issued.Hosts {
		i := slices.IndexFunc(sets, func(set agentLines) bool { return slices.Equal(set.Lines, host.Lines) })
		if i < 0 {
			sets, i = append(sets, agentLines{Lines: host.Lines}), len(sets)
		}
		sets[i].Hosts = append(sets[i].Hosts, host.Name)
	}
	known := false
	if !f.DryRun() {
		var warning string
		if known, warning = tryInstaller(ctx, *installer, target); warning != "" {
			shared.WriteLine(out, warning+"\n")
		}
		for i := range sets {
			sets[i].InstallCommand = installer.command(known, "", lineTexts(sets[i].Lines))
		}
	}
	printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
	if err != nil {
		return err
	}
	if !beside && printer.Format() != output.FormatTable {
		return printer.Document(sets)
	}
	return writeAgentCommands(command, f, issued, sets, known, beside)
}

func writeAgentCommands(command *cobra.Command, f *cli.Factory, issued *api.HostPermissions, sets []agentLines, known, beside bool) error {
	out, commands := command.ErrOrStderr(), command.OutOrStdout()
	if beside {
		commands = out
	}
	quiet := f.Config().Quiet()
	for _, set := range sets {
		names := shared.Summarize(set.Hosts, maxPrepareHosts)
		if f.DryRun() {
			shared.WriteLine(out, "With the agent, so a command adds these lines on "+names+":")
			for _, line := range set.Lines {
				shared.WriteLine(out, "  "+line.Line)
			}
			continue
		}
		if !quiet {
			what := "this command"
			if !known {
				what = "these lines together"
			}
			shared.WriteLine(out, "With the agent: on "+names+" run "+what+". It holds no token; on a machine that has not joined it asks for one.")
		}
		if _, err := fmt.Fprintln(commands, set.InstallCommand); err != nil {
			return err
		}
	}
	if !quiet {
		writeLineNotes(out, issued)
	}
	if f.DryRun() && !beside {
		shared.WriteLine(out, "Nothing was changed (--dry-run).")
	}
	return nil
}

// serverInstaller is nil when the server hands out no installer.
func serverInstaller(ctx context.Context, f *cli.Factory, client api.Client) (*agentInstaller, profile.Target, error) {
	target, err := f.ResolveTarget()
	if err != nil {
		return nil, target, err
	}
	inventory, ok := client.(api.InventoryClient)
	if !ok {
		return nil, target, nil
	}
	key, err := inventory.ControllerKey(ctx)
	var apiErr *api.Error
	if errors.As(err, &apiErr) && (apiErr.Status == 503 || apiErr.Status == 404) {
		return nil, target, nil // no agent gateway
	}
	if err != nil {
		return nil, target, fmt.Errorf("read the controller key: %w", err)
	}
	installer, err := installerOf(key)
	return installer, target, err
}

// linesForNewHost are what a host that was just added needs. The host stays when
// they are refused, and no token is made.
func linesForNewHost(ctx context.Context, client api.Client, host api.Host, assignments []string) (*api.HostPermissions, error) {
	issued, err := issueLines(ctx, client, []string{host.Metadata.ID}, assignments, nil, false)
	if err != nil {
		name, prepare := shellWord(host.Metadata.Name), ""
		for _, assignment := range assignments {
			prepare += " --for " + shared.ShellQuote(assignment)
		}
		// As text: the hint of an API error would hide the next step.
		return nil, clierr.Detailed(clierr.ExitFailure, errors.New(err.Error()), "the host was added, but no command was made for it. When that is corrected:",
			"machinarchy hosts enroll "+name+"   and when it has joined   machinarchy hosts prepare "+name+prepare)
	}
	return issued, nil
}
