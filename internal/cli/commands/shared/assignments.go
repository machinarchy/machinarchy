package shared

import (
	"context"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
)

func AllAssignments(ctx context.Context, client api.ConfigurationClient) ([]api.ConfigAssignment, error) {
	assignments, err := Collect(func(cursor string) (api.Page[api.ConfigAssignment], error) {
		return client.ListConfigAssignments(ctx, cursor)
	})
	if err != nil {
		return nil, ConfigurationError("reach configurations", err)
	}
	slices.SortFunc(assignments, func(a, b api.ConfigAssignment) int { return strings.Compare(a.Name, b.Name) })

	return assignments, nil
}

func CompleteAssignmentNames(f *cli.Factory) cobra.CompletionFunc {
	return func(command *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		if len(args) > 0 {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if configurations, ok := client.(api.ConfigurationClient); ok {
			if all, err := AllAssignments(ctx, configurations); err == nil {
				for _, assignment := range all {
					names = append(names, assignment.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	}
}
