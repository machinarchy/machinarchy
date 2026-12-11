package shared

import (
	"slices"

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

// completeHostNames completes the NAME argument of the hosts commands.
func CompleteHostNames(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if client != nil {
			if hosts, err := ListAllHosts(ctx, client, api.HostQuery{}); err == nil {
				for _, host := range hosts {
					names = append(names, host.Metadata.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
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
