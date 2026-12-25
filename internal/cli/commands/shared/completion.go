package shared

import (
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
)

// completeChildren sets one completion function on the named subcommands.
func CompleteChildren(parent *cobra.Command, complete cobra.CompletionFunc, names ...string) {
	for _, child := range parent.Commands() {
		if slices.Contains(names, child.Name()) {
			child.ValidArgsFunction = complete
		}
	}
}

// CompleteHostNames completes the NAME argument of the hosts commands, with
// the host's status beside it. Only hosts that pass every keep are offered.
func CompleteHostNames(f *cli.Factory, keep ...func(api.Host) bool) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var choices []cli.Choice
		if client != nil {
			if hosts, err := ListAllHosts(ctx, client, api.HostQuery{}); err == nil {
				for _, host := range hosts {
					if !slices.ContainsFunc(keep, func(wanted func(api.Host) bool) bool { return !wanted(host) }) {
						choices = append(choices, HostChoice(host))
					}
				}
			}
		}

		return cli.CompletionChoices(choices, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}

// HostChoice offers a host with its status.
func HostChoice(host api.Host) cli.Choice {
	status, _ := HostReadiness(host)

	return cli.Choice{Name: host.Metadata.Name, About: status}
}

// HasKeyToCheck says that a host waits for a person to look at its SSH key.
func HasKeyToCheck(host api.Host) bool {
	status, _ := HostReadiness(host)

	return status == StatusKey || status == StatusKeyChange
}

// CompleteTags completes the last key=value of a comma-separated --tagged
// with the tags of the hosts.
func CompleteTags(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		if client == nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		hosts, err := ListAllHosts(ctx, client, api.HostQuery{})
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		done, part := SplitList(toComplete)

		return CompleteList(TagChoices(hosts), done, part), cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveNoSpace
	}
}

// TagChoices are the tags of hosts, as key=value.
func TagChoices(hosts []api.Host) []cli.Choice {
	seen := map[string]bool{}
	var pairs []string
	for _, host := range hosts {
		for key, value := range host.Metadata.Labels {
			if pair := key + "=" + value; !seen[pair] {
				seen[pair] = true
				pairs = append(pairs, pair)
			}
		}
	}
	slices.Sort(pairs)
	choices := make([]cli.Choice, len(pairs))
	for i, pair := range pairs {
		choices[i].Name = pair
	}

	return choices
}

// SplitList cuts a comma-separated value into the finished entries, with the
// last comma, and the one being typed.
func SplitList(value string) (done, part string) {
	i := strings.LastIndex(value, ",") + 1

	return value[:i], value[i:]
}

// CompleteList completes the last entry of a comma-separated value. What is in
// the list already is not offered again. After a comma there are no
// descriptions: with them the script of Cobra for bash escapes the comma and
// then finds that no candidate fits.
func CompleteList(choices []cli.Choice, done, part string) []string {
	listed := strings.Split(done, ",")
	left := slices.DeleteFunc(slices.Clone(choices), func(choice cli.Choice) bool { return slices.Contains(listed, choice.Name) })
	found := cli.CompletionChoices(left, part)
	if done == "" {
		return found
	}
	for i := range found {
		name, _, _ := strings.Cut(found[i], "\t")
		found[i] = done + name
	}

	return found
}

// completionRecent is how many recent runs or plans are offered.
const completionRecent = 20

// CompleteRunIDs offers the most recent runs, with their result.
func CompleteRunIDs(f *cli.Factory) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var choices []cli.Choice
		if client != nil {
			if page, err := client.ListOperations(ctx, api.OperationQuery{Limit: completionRecent}); err == nil {
				for _, item := range page.Items {
					choices = append(choices, cli.Choice{Name: ShortRunID(item.ID), About: runResultWords(item)})
				}
			}
		}

		return cli.CompletionChoices(choices, strings.ToLower(toComplete)), cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	})
}

// CompletePlanIDs offers the most recent plans, with the assignment and when
// the plan was made.
func CompletePlanIDs(f *cli.Factory) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		configurations, ok := client.(api.ConfigurationClient)
		if !ok {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		page, err := configurations.ListConfigPlans(ctx, "", "")
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		names := map[string]string{}
		if len(page.Items) > 0 {
			if all, err := AllAssignments(ctx, configurations); err == nil {
				for _, assignment := range all {
					names[assignment.ID] = assignment.Name
				}
			}
		}
		choices := make([]cli.Choice, 0, completionRecent)
		for _, plan := range page.Items[:min(len(page.Items), completionRecent)] {
			about := strings.TrimSpace(names[plan.AssignmentID] + " " + LocalTime(plan.CreatedAt))
			if plan.Applied {
				about += ", applied"
			}
			choices = append(choices, cli.Choice{Name: plan.ID, About: about})
		}

		return cli.CompletionChoices(choices, toComplete), cobra.ShellCompDirectiveNoFileComp | cobra.ShellCompDirectiveKeepOrder
	})
}

// completeAccessNames completes an access entry name (argument or --access).
func CompleteAccessNames(f *cli.Factory, firstArgOnly bool) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if firstArgOnly && len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if client != nil {
			profiles, err := Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
				return client.ListAccessProfiles(ctx, cursor)
			})
			if err == nil {
				for _, profile := range profiles {
					names = append(names, profile.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

// CompleteCapabilities offers the capabilities known today, marked as such.
func CompleteCapabilities(_ *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
	choices := make([]cli.Choice, len(KnownCapabilities))
	for i, name := range KnownCapabilities {
		choices[i] = cli.Choice{Name: name, About: "known, the server decides"}
	}

	return cli.CompletionChoices(choices, toComplete), cobra.ShellCompDirectiveNoFileComp
}
