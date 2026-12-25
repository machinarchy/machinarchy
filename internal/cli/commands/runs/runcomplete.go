package runs

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
)

// registerRunCompletions wires tab completion for `run`: where to run, run
// IDs, the hosts of a run and the known capabilities. Like the other
// completions it asks the server with the saved credential, never prompts and
// offers nothing when the server cannot be asked.
func registerRunCompletions(command *cobra.Command, f *cli.Factory) {
	command.ValidArgsFunction = completeRunArgs(f)
	for name, complete := range map[string]cobra.CompletionFunc{
		"on":     completeTargets(f, true),
		"except": completeTargets(f, false),
		"host":   completeRunHost(f),
		"do":     shared.CompleteCapabilities,
		"stream": cli.CompleteFixed("stdout", "stderr"),
		"state":  cli.CompleteFixed(runStates...),
	} {
		cli.CompleteFlag(command, name, complete)
	}
}

// runStates are the states of a run, as --state takes them.
var runStates = []string{"PendingApproval", "Queued", "Running", "CancelRequested", "Succeeded", "PartiallySucceeded",
	"Failed", "Cancelled", "TimedOut", "Interrupted"}

// completeTargets completes the last entry of a comma-separated --on or
// --except with what the run can reach: the hosts of the chosen environment, or
// of every one when none is chosen; for --on also all and key=value tags.
func completeTargets(f *cli.Factory, tags bool) cobra.CompletionFunc {
	return func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		if client == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		environment, err := shared.ScopeEnvironment(ctx, client, f.Config().Environment())
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		hosts, err := shared.ListAllHosts(ctx, client, api.HostQuery{EnvironmentID: environment})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		done, part := shared.SplitList(toComplete)
		selector := strings.Contains(done, "=") // tags and names do not mix
		var choices []cli.Choice
		if !selector {
			for _, host := range hosts {
				choices = append(choices, shared.HostChoice(host))
			}
			if tags && done == "" {
				choices = append(choices, cli.Choice{Name: allHosts, About: "every host"})
			}
		}
		if tags && (done == "" || selector) {
			choices = append(choices, shared.TagChoices(hosts)...)
		}
		slices.SortStableFunc(choices, func(a, b cli.Choice) int { return strings.Compare(a.Name, b.Name) })

		return shared.CompleteList(choices, done, part), cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
	}
}

// allHosts is the --on word for every host.
const allHosts = "all"

// completeRunArgs offers the most recent runs, with the result beside them.
func completeRunArgs(f *cli.Factory) cobra.CompletionFunc {
	recent := shared.CompleteRunIDs(f)

	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if command.Flags().Changed("on") || command.Flags().Changed("group") {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		return recent(command, args, toComplete)
	}
}

// completeRunHost completes --host: the hosts of the run named first, or any
// host when the command lists runs.
func completeRunHost(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		if client == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}

		var names []string
		if len(args) > 0 {
			id, err := shared.ResolveRunID(ctx, client, args[0])
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			op, err := client.GetOperation(ctx, id)
			if err != nil {
				return nil, cobra.ShellCompDirectiveNoFileComp
			}
			for _, target := range op.Status.Targets {
				names = append(names, target.Spec.DisplayName)
			}
		} else if hosts, err := shared.ListAllHosts(ctx, client, api.HostQuery{}); err == nil {
			for _, host := range hosts {
				names = append(names, host.Metadata.Name)
			}
		}
		slices.Sort(names)

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}
