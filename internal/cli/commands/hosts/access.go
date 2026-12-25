package hosts

import (
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newHostsAgentTokensCommand(f *cli.Factory) *cobra.Command {
	command := &cobra.Command{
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
				rows = append(rows, []string{t.ID, shared.OrDash(t.HostID), shared.OrDash(t.Hostname), shared.LocalTime(t.ExpiresAt), state})
			}
			return shared.PrintList(command, f, tokens, ids, []string{"ID", "HOST", "HOSTNAME", "EXPIRES", "STATE"}, rows)
		},
	}
	command.AddCommand(newHostsAgentTokensRevokeCommand(f))

	return command
}

// newHostsAgentTokensRevokeCommand ends an unused token by its ID, for a token
// whose secret was lost or went to the wrong place.
func newHostsAgentTokensRevokeCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:   "revoke ID",
		Short: "Revoke an unused agent enrolment token (owner)",
		Long: "Revokes an enrolment token that no agent has used, so it can no longer enrol one. Only its ID is needed, not the token\n" +
			"itself. You confirm by typing the ID (in a script: --confirm ID); --yes is not enough. An agent that has already enrolled is\n" +
			"ended with 'machinarchy hosts revoke-agent'.",
		Example: "  machinarchy hosts agent-tokens revoke enr-3f9 --confirm enr-3f9",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			id := strings.TrimSpace(args[0])
			if id == "" {
				return clierr.Usagef("the ID of the token is empty")
			}
			_, access, err := shared.AccessClient(command.Context(), f)
			if err != nil {
				return err
			}
			if err := f.ConfirmTyped(fmt.Sprintf("Revoke agent enrolment token %s? It can no longer enrol an agent.", sanitize.Line(id)), id); err != nil {
				return err
			}
			if err := access.RevokeEnrollmentToken(command.Context(), id); err != nil {
				return fmt.Errorf("revoke agent token: %w", err)
			}

			return shared.PrintMessage(command, f, msg.Get("host.agent_token_revoked").With(msg.Vars{"id": sanitize.Line(id)}))
		},
	}
}
