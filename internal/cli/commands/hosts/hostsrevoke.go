package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/clierr"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/msg"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// agentOfHost finds the agent enrolled for a host: the one the server says is
// bound to it. An older server does not say; there it is the agent that used one
// of the host's enrolment tokens. Agents that are already revoked are ignored.
// It refuses rather than guesses when there is none or more than one.
func agentOfHost(ctx context.Context, access api.AccessClient, inventory api.InventoryClient, host api.Host) (string, error) {
	revoked := map[string]bool{}
	if raw, err := inventory.ListAgents(ctx); err == nil {
		var listed struct {
			Items []struct {
				ID        string     `json:"id"`
				HostID    string     `json:"hostId"`
				RevokedAt *time.Time `json:"revokedAt"`
			} `json:"items"`
		}
		if json.Unmarshal(raw, &listed) == nil {
			for _, agent := range listed.Items {
				revoked[agent.ID] = agent.RevokedAt != nil
				if agent.HostID != "" && agent.HostID == host.Metadata.ID && agent.RevokedAt == nil {
					return agent.ID, nil
				}
			}
		}
	}
	tokens, err := access.ListEnrollmentTokens(ctx)
	if err != nil {
		return "", fmt.Errorf("list agent tokens: %w", err)
	}
	var candidates []string
	seen := map[string]bool{}
	for _, token := range tokens {
		if id := token.UsedByAgent; token.HostID == host.Metadata.ID && id != "" && !seen[id] && !revoked[id] {
			seen[id] = true
			candidates = append(candidates, id)
		}
	}
	name := sanitize.Line(host.Metadata.Name)
	switch len(candidates) {
	case 1:
		return candidates[0], nil
	case 0:
		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("no active agent found for host %q", name),
			"the server did not report an enrolled agent for this host; 'hosts agent-tokens' shows the ID as 'used by ID'",
			"machinarchy hosts revoke-agent "+name+" --agent-id ID")
	default:
		quoted := make([]string, len(candidates))
		for i, id := range candidates {
			quoted[i] = sanitize.Line(id)
		}

		return "", clierr.Detailed(clierr.ExitUsage, fmt.Errorf("host %q has %d active agents: %s", name, len(candidates), strings.Join(quoted, ", ")),
			"choose the one to revoke", "machinarchy hosts revoke-agent "+name+" --agent-id ID")
	}
}

func newHostsRevokeAgentCommand(f *cli.Factory) *cobra.Command {
	var agentID string
	var unused bool
	command := &cobra.Command{
		Use:   "revoke-agent [NAME] [--agent-id ID | --unused]",
		Short: "Revoke an agent's identity so it can no longer serve commands (owner)",
		Long: "Revokes the agent identity, so the agent can no longer serve commands. The host stays in the inventory and the machine is\n" +
			"not touched. You confirm by typing the host's name (in a script: --confirm NAME); --yes is not enough. A host in a protected\n" +
			"env also needs the env's name. The server says which agent serves the host; if the host has none, or an older server names\n" +
			"several or none, give --agent-id ID (the ID that 'machinarchy hosts agent-tokens' shows as 'used by ID').\n\n" +
			"An identity whose host is gone is revoked by --agent-id ID alone, confirmed by typing the ID. --unused shows every identity\n" +
			"that has no host and revokes them all after asking (in a script: --yes).",
		Example: "  machinarchy hosts revoke-agent web-01\n  machinarchy hosts revoke-agent --agent-id agent-3f9 --confirm agent-3f9\n  machinarchy hosts revoke-agent --unused",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			agentID = strings.TrimSpace(agentID)
			switch {
			case unused && (len(args) > 0 || agentID != ""):
				return clierr.Usagef("--unused takes no NAME and no --agent-id")
			case !unused && len(args) == 0 && agentID == "":
				return clierr.Usagef("name the host, or give --agent-id ID or --unused")
			}
			client, access, inventory, err := shared.AccessClients(command.Context(), f)
			if err != nil {
				return err
			}
			switch {
			case unused:
				return revokeUnusedAgents(command, f, inventory)
			case len(args) == 0:
				return revokeAgentByID(command, f, inventory, agentID)
			}

			return revokeAgentOfHost(command, f, client, access, inventory, args[0], agentID)
		},
	}
	command.Flags().StringVar(&agentID, "agent-id", "", "ID of the agent to revoke")
	command.Flags().BoolVar(&unused, "unused", false, "Revoke every identity that has no host")

	return command
}

func revokeAgentOfHost(command *cobra.Command, f *cli.Factory, client api.Client, access api.AccessClient, inventory api.InventoryClient, given, agentID string) error {
	host, err := shared.FindHost(command.Context(), f, client, given)
	if err != nil {
		return err
	}
	if agentID == "" {
		if agentID, err = agentOfHost(command.Context(), access, inventory, host); err != nil {
			return err
		}
	}
	env, protected, err := hostEnvName(command.Context(), f, client, host)
	if err != nil {
		return err
	}
	if err := shared.ConfirmProtectedEnv(f, env, protected); err != nil {
		return err
	}
	name := sanitize.Line(host.Metadata.Name)
	if err := f.ConfirmTyped(fmt.Sprintf("Revoke agent %s of host %q? It can no longer serve commands.", sanitize.Line(agentID), name), host.Metadata.Name); err != nil {
		return err
	}
	if err := inventory.RevokeAgent(command.Context(), agentID); err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}

	return shared.PrintMessage(command, f, msg.Get("host.agent_revoked").With(msg.Vars{"host": name, "agent": sanitize.Line(agentID)}))
}

// listedAgent is what the CLI reads of an enrolled agent.
type listedAgent struct {
	ID         string    `json:"id"`
	Hostname   string    `json:"hostname"`
	HostID     string    `json:"hostId"`
	LastSeenAt time.Time `json:"lastSeenAt"`
	Connected  bool      `json:"connected"`
	// Unused: the server says it has no host and is not a development agent of
	// the shared token. An older server never says so.
	Unused    bool       `json:"unused"`
	RevokedAt *time.Time `json:"revokedAt"`
	// SharedSince is set while two machines use the identity; Address is
	// where the last renewal came from, OtherAddress the other one.
	SharedSince  *time.Time `json:"sharedSince"`
	Address      string     `json:"address"`
	OtherAddress string     `json:"otherAddress"`
	// CanSettle is true once one of the two has renewed alone long enough.
	CanSettle    bool   `json:"canSettle"`
	AgentVersion string `json:"agentVersion"`
	// AvailableVersion is the newer release the server carries, "" if none.
	AvailableVersion string `json:"availableVersion"`
}

func listAgents(ctx context.Context, inventory api.InventoryClient) ([]listedAgent, error) {
	raw, err := inventory.ListAgents(ctx)
	if err != nil {
		return nil, fmt.Errorf("list agents: %w", err)
	}
	var listed struct {
		Items []listedAgent `json:"items"`
	}
	if err := json.Unmarshal(raw, &listed); err != nil {
		return nil, fmt.Errorf("read the list of agents: %w", err)
	}

	return listed.Items, nil
}

// revokeAgentByID revokes an identity that has no host to name. One that has a
// host is revoked by that name, which also guards a protected env.
func revokeAgentByID(command *cobra.Command, f *cli.Factory, inventory api.InventoryClient, agentID string) error {
	agents, err := listAgents(command.Context(), inventory)
	if err != nil {
		return err
	}
	clean := sanitize.Line(agentID)
	for _, agent := range agents {
		if agent.ID == agentID && agent.HostID != "" {
			return clierr.Detailed(clierr.ExitUsage, fmt.Errorf("agent %s serves a host", clean), "name the host too",
				"machinarchy hosts revoke-agent NAME --agent-id "+clean)
		}
	}
	if err := f.ConfirmTyped(fmt.Sprintf("Revoke agent %s? It can no longer serve commands.", clean), agentID); err != nil {
		return err
	}
	if err := inventory.RevokeAgent(command.Context(), agentID); err != nil {
		return fmt.Errorf("revoke agent: %w", err)
	}

	return shared.PrintMessage(command, f, msg.Get("host.identity_revoked").With(msg.Vars{"agent": clean}))
}

// revokeUnusedAgents shows the identities that have no host, asks, and revokes
// them.
func revokeUnusedAgents(command *cobra.Command, f *cli.Factory, inventory api.InventoryClient) error {
	agents, err := listAgents(command.Context(), inventory)
	if err != nil {
		return err
	}
	unused := slices.DeleteFunc(agents, func(agent listedAgent) bool { return !agent.Unused || agent.HostID != "" })
	if len(unused) == 0 {
		return shared.PrintMessage(command, f, msg.Get("host.no_unused_agents"))
	}
	for _, agent := range unused {
		seen := "last seen " + shared.LocalTime(agent.LastSeenAt)
		if agent.Connected {
			seen = "connected now"
		}
		if _, err := fmt.Fprintf(command.OutOrStdout(), "%s  %s  %s\n", sanitize.Line(agent.ID), sanitize.Line(agent.Hostname), seen); err != nil {
			return err
		}
	}
	confirmed, err := f.Confirm(fmt.Sprintf("Revoke these %d agent identities? Each can then no longer serve commands.", len(unused)))
	if err != nil {
		return err
	}
	if !confirmed {
		return clierr.Newf(clierr.ExitFailure, "", "aborted; nothing was changed")
	}
	for i, agent := range unused {
		if err := inventory.RevokeAgent(command.Context(), agent.ID); err != nil {
			return fmt.Errorf("revoke agent %s (%d of %d were revoked before it): %w", sanitize.Line(agent.ID), i, len(unused), err)
		}
		if err := shared.PrintMessage(command, f, msg.Get("host.identity_revoked").With(msg.Vars{"agent": sanitize.Line(agent.ID)})); err != nil {
			return err
		}
	}

	return nil
}
