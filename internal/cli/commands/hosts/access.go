package hosts

import (
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
)

func newHostsAgentTokensCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "agent-tokens",
		Example: "  machinarchy hosts agent-tokens",
		Short:   "List agent enrolment tokens (never their secrets)",
		Args:    cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			_, access, err := shared.AccessClient(command.Context(), f)
			if err != nil {
				return err
			}
			tokens, err := access.ListEnrollmentTokens(command.Context())
			if err != nil {
				return fmt.Errorf("list agent tokens: %w", err)
			}
			rows := make([][]string, 0, len(tokens))
			ids := make([]string, 0, len(tokens))
			for _, t := range tokens {
				ids = append(ids, t.ID)
				state := "unused"
				switch {
				case t.RevokedAt != nil:
					state = "revoked"
				case t.UsedAt != nil:
					state = "used by " + t.UsedByAgent
				case time.Now().After(t.ExpiresAt):
					state = "expired"
				}
				rows = append(rows, []string{t.ID, shared.OrDash(t.HostID), shared.OrDash(t.Hostname), t.ExpiresAt.Format(time.RFC3339), state})
			}
			return shared.PrintList(command, f, tokens, ids, []string{"ID", "HOST", "HOSTNAME", "EXPIRES", "STATE"}, rows)
		},
	}
}
