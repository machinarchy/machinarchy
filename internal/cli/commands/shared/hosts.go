package shared

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func ResolveProfile(command *cobra.Command, client api.Client, nameOrID string) (string, error) {
	profiles, err := Collect(func(cursor string) (api.Page[api.AccessProfile], error) {
		return client.ListAccessProfiles(command.Context(), cursor)
	})
	if err != nil {
		return "", fmt.Errorf("list access profiles: %w", err)
	}
	for _, profile := range profiles {
		if profile.ID == nameOrID || strings.EqualFold(profile.Name, nameOrID) {
			return profile.ID, nil
		}
	}
	return "", clierr.Newf(clierr.ExitNotFound, "", "access profile %q was not found", nameOrID)
}
