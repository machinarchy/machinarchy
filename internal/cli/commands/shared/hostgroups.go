package shared

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
)

func AllGroups(ctx context.Context, client api.GroupClient) ([]api.HostGroup, error) {
	groups, err := Collect(func(cursor string) (api.Page[api.HostGroup], error) {
		return client.ListHostGroups(ctx, cursor)
	})
	if err != nil {
		return nil, fmt.Errorf("list groups: %w", err)
	}
	slices.SortFunc(groups, func(a, b api.HostGroup) int { return strings.Compare(a.Name, b.Name) })

	return groups, nil
}

// completeGroupFlag completes a flag that takes a group name.
func CompleteGroupFlag(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if groups, ok := client.(api.GroupClient); ok {
			if all, err := AllGroups(ctx, groups); err == nil {
				for _, group := range all {
					names = append(names, group.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}

func RegisterGroupFlagCompletion(command *cobra.Command, f *cli.Factory, flag string) {
	if err := command.RegisterFlagCompletionFunc(flag, CompleteGroupFlag(f)); err != nil {
		panic(err.Error()) // the flag is defined by the caller
	}
}
