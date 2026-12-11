package shared

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

func PolicyClient(command *cobra.Command, f *cli.Factory) (api.ConfigPolicyClient, error) {
	client, err := f.NewAPIClient(command.Context())
	if err != nil {
		return nil, err
	}
	policies, ok := client.(api.ConfigPolicyClient)
	if !ok {
		return nil, clierr.Newf(clierr.ExitFailure, "", "this client cannot work with config policies")
	}

	return policies, nil
}

// policyError names the refusal of a server that predates config policies.
func PolicyError(action string, err error) error {
	if NotFound(err) {
		return clierr.Newf(clierr.ExitNotFound, "upgrade the server", "this server has no config policies (it may predate them)")
	}

	return fmt.Errorf("%s: %w", action, err)
}
