package schedules

import (
	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
)

func completeScheduleNames(f *cli.Factory) cobra.CompletionFunc {
	return cli.CompleteFirst(func(command *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		ctx, cancel, client := f.CompletionClient(command)
		defer cancel()
		var names []string
		if schedules, ok := client.(api.ScheduleClient); ok {
			if all, err := allSchedules(ctx, schedules); err == nil {
				for _, schedule := range all {
					names = append(names, schedule.Name)
				}
			}
		}

		return cli.CompletionNames(names, toComplete), cobra.ShellCompDirectiveNoFileComp
	})
}
