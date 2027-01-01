package hosts

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// hostAgent is what `hosts` shows of the agent of a host.
type hostAgent struct {
	Version string `json:"version" yaml:"version"`
	// AvailableVersion is the newer release the server carries.
	AvailableVersion string `json:"availableVersion,omitempty" yaml:"availableVersion,omitempty"`
}

// agentHosts are the agents of the listed hosts that are reached through one.
type agentHosts struct {
	// asked is set when a listed host has an agent, so the agents were asked.
	asked bool
	// failed is set when they could not be read.
	failed bool
	byHost map[string]hostAgent
	// update is the command for one that is behind, "" when none is.
	update string
}

// loadAgents reads the agents only when one of the hosts is reached through an
// agent. A list that cannot be read never stops the command.
func loadAgents(ctx context.Context, client api.Client, facts *hostFacts, listed []api.Host) agentHosts {
	var found agentHosts
	for _, host := range listed {
		found.asked = found.asked || facts.howOf(host) == "agent"
	}
	inventory, ok := client.(api.InventoryClient)
	if !found.asked || !ok {
		found.asked = false
		return found
	}
	all, err := listAgents(ctx, inventory)
	if err != nil {
		found.failed = true
		return found
	}
	found.byHost = map[string]hostAgent{}
	for _, agent := range all {
		if agent.HostID != "" && agent.RevokedAt == nil && agent.AgentVersion != "" {
			found.byHost[agent.HostID] = hostAgent{Version: agent.AgentVersion, AvailableVersion: agent.AvailableVersion}
		}
	}

	return found
}

// text is one cell or line: the version, and the newer one if there is one.
func (a agentHosts) text(hostID string) string {
	if a.failed {
		return "could not be read"
	}
	agent, ok := a.byHost[hostID]
	if !ok {
		return "-"
	}
	text := sanitize.Line(strings.TrimPrefix(agent.Version, "v"))
	if releaseTag(agent.AvailableVersion) != "" {
		text += " (" + agent.AvailableVersion + " is available)"
	}

	return text
}

var releasePattern = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)

// releaseTag is the tag of a release the server named, "" for anything else:
// it goes into a command that a person runs as root.
func releaseTag(version string) string {
	if !releasePattern.MatchString(version) {
		return ""
	}

	return "v" + version
}

// updateCommand updates an agent with the installer of the server, which holds
// that release, else with the one from GitHub.
func updateCommand(ctx context.Context, f *cli.Factory, client api.Client, tag string) string {
	installer, target, err := serverInstaller(ctx, f, client)
	if err != nil || installer == nil {
		return updateAgentCommand(tag)
	}
	return installer.command(installer.knownCertificate(target), "", nil)
}

// updateAgentCommand runs the installer of that release without an install
// blob: it replaces the program, keeps settings and identity, and restarts it.
func updateAgentCommand(tag string) string {
	return fmt.Sprintf(privateFolder+" curl --fail --location --proto '=https' --proto-redir '=https' --tlsv1.2 "+
		"--remote-name https://github.com/machinarchy/machinarchy-agent/releases/download/%s/install.sh && sudo bash install.sh)", tag)
}

// updateTag is the tag to update to, "" when no listed agent is behind.
func (a agentHosts) updateTag(listed []api.Host) string {
	for _, host := range listed {
		if tag := releaseTag(a.byHost[host.Metadata.ID].AvailableVersion); tag != "" {
			return tag
		}
	}

	return ""
}
