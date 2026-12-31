package hosts

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/machinarchy/machinarchy/internal/cli"
	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/output"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func newHostsShowCommand(f *cli.Factory) *cobra.Command {
	return &cobra.Command{
		Use:     "show NAME",
		Short:   "Show a host: status, address, access, env, tags, keys, facts and recent runs",
		Example: "  machinarchy hosts show web-01\n  machinarchy hosts show web-01 -o json",
		Args:    cobra.ExactArgs(1),
		RunE: func(command *cobra.Command, args []string) error {
			printer, err := f.Printer(command.OutOrStdout(), output.FormatTable)
			if err != nil {
				return err
			}
			client, err := f.NewAPIClient(command.Context())
			if err != nil {
				return err
			}
			found, err := shared.FindHost(command.Context(), f, client, args[0])
			if err != nil {
				return err
			}
			host, err := client.GetHost(command.Context(), found.Metadata.ID)
			if err != nil {
				return fmt.Errorf("read host: %w", err)
			}
			facts, err := loadHostFacts(command.Context(), client, []api.Host{*host})
			if printer.Format() != output.FormatTable {
				// A document is printed also when the lookups fail.
				document := hostDetail{Metadata: host.Metadata, Spec: host.Spec, Status: host.Status, Facts: host.Facts}
				if err == nil {
					if agent, ok := loadAgents(command.Context(), client, facts, []api.Host{*host}).byHost[host.Metadata.ID]; ok {
						document.Agent = &agent
					}
				}

				return printer.Document(document)
			}
			if err != nil {
				return err
			}
			agents := loadAgents(command.Context(), client, facts, []api.Host{*host})
			if tag := agents.updateTag([]api.Host{*host}); tag != "" {
				agents.update = updateCommand(command.Context(), f, client, tag)
			}
			runs, runsErr := client.ListOperations(command.Context(), api.OperationQuery{HostID: host.Metadata.ID, Limit: 5})

			_, err = fmt.Fprint(command.OutOrStdout(), renderHost(*host, facts, agents, runs.Items, runsErr))

			return err
		},
	}
}

// hostDetail is the -o document of `hosts show`. Unlike a listed host it
// always has facts, null when none are stored.
type hostDetail struct {
	Metadata api.HostMetadata `json:"metadata" yaml:"metadata"`
	Spec     api.HostSpec     `json:"spec" yaml:"spec"`
	Status   api.HostStatus   `json:"status" yaml:"status"`
	Facts    *api.HostFacts   `json:"facts" yaml:"facts"`
	// Agent is the agent of a host that is reached through one.
	Agent *hostAgent `json:"agent,omitempty" yaml:"agent,omitempty"`
}

// renderFacts writes the facts a host reported, which are untrusted text.
func renderFacts(line func(label, value string), facts *api.HostFacts) {
	if facts == nil {
		line("Facts", "none reported")
		return
	}
	line("Facts", "collected "+facts.CollectedAt.Local().Format("2006-01-02 15:04"))
	system := strings.TrimSpace(facts.OSName + " " + facts.OSVersion)
	if system == "" {
		system = facts.OSPlatform
	} else {
		system += " (" + facts.OSPlatform + ")"
	}
	line("OS", sanitize.Line(system))
	line("Kernel", shared.ValueOrDash(sanitize.Line(facts.Kernel)))
	line("Architecture", sanitize.Line(facts.Architecture))
	line("CPUs", fmt.Sprintf("%d", facts.LogicalCPUs))
	line("Memory", formatCapacity(facts.Memory))
	line("Root disk", formatCapacity(facts.RootFS))
	if len(facts.Disks) == 0 {
		line("Disks", "not reported")
	}
	for _, d := range facts.Disks {
		kind := strings.TrimSpace(d.Filesystem + " " + d.Device)
		line("Disk", sanitize.Line(d.Mount)+": "+formatCapacity(&api.HostCapacity{TotalBytes: d.TotalBytes, AvailableBytes: d.AvailableBytes})+
			" ("+shared.ValueOrDash(sanitize.Line(kind))+")")
	}
	if len(facts.Interfaces) == 0 {
		line("Interfaces", "not reported")
	}
	for _, i := range facts.Interfaces {
		state := "down"
		if i.Up {
			state = "up"
		}
		text := sanitize.Line(i.Name) + ": " + state
		if i.MAC != "" {
			text += ", " + sanitize.Line(i.MAC)
		}
		if len(i.Addresses) > 0 {
			text += ", " + sanitize.Line(strings.Join(i.Addresses, " "))
		}
		line("Interface", text)
	}
	for _, key := range slices.Sorted(maps.Keys(facts.Custom)) {
		line("Custom fact", sanitize.Line(key)+"="+sanitize.Line(facts.Custom[key]))
	}
	if facts.CustomTruncated {
		line("Custom facts", "incomplete: the host left some input out")
	}
}

func formatCapacity(c *api.HostCapacity) string {
	if c == nil {
		return "not reported"
	}

	return formatBytes(c.AvailableBytes) + " free of " + formatBytes(c.TotalBytes)
}

// formatBytes writes a size with a binary unit, one decimal above 1 KiB.
func formatBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"}
	value, unit := float64(n)/1024, 0
	for value >= 1024 && unit < len(units)-1 {
		value /= 1024
		unit++
	}

	return fmt.Sprintf("%.1f %s", value, units[unit])
}

// renderHost shows the separate things a person needs to tell apart.
func renderHost(host api.Host, facts *hostFacts, agents agentHosts, runs []api.OperationSummary, runsErr error) string {
	var b strings.Builder
	plain, reason := shared.HostReadiness(host)
	line := func(label, value string) { fmt.Fprintf(&b, "%-14s %s\n", label+":", value) }

	line("Name", sanitize.Line(host.Metadata.Name))
	statusText := plain
	if reason != "" && plain != shared.StatusReady {
		statusText += " (" + sanitize.Line(reason) + ")"
	}
	line("Status", statusText)
	line("Last check", lastCheck(host))
	line("Env", sanitize.Line(facts.envOf(host)))
	address := host.Spec.AccessTarget.Endpoint
	if address == "" {
		address = "-"
	}
	line("Address", sanitize.Line(address))
	line("How", facts.howOf(host))
	if agents.asked {
		line("Agent", agents.text(host.Metadata.ID))
		if agents.update != "" {
			line("Update", "run this on the machine:")
			b.WriteString(agents.update + "\n")
		}
	}
	line("Tags", shared.ValueOrDash(sanitize.Line(formatTags(host.Metadata.Labels))))
	for _, condition := range host.Status.Conditions {
		text := condition.Status
		if condition.Reason != "" {
			text += " (" + sanitize.Line(condition.Reason) + ")"
		}
		if condition.Message != "" {
			text += ": " + sanitize.Line(condition.Message)
		}
		line(sanitize.Line(condition.Type), text)
		explanation := (*group.Explanation)(condition.Explanation)
		for _, said := range explanation.Text() {
			fmt.Fprintf(&b, "%-14s %s\n", "", said)
		}
		// Not the command that was just run.
		if command := explanation.CommandLine(); command != "" && !strings.HasPrefix(command, "machinarchy hosts show ") {
			fmt.Fprintf(&b, "%-14s   %s\n", "", command)
		}
	}
	trusted := make(map[string]bool, len(host.Spec.AccessTarget.Trust))
	for _, fingerprint := range host.Spec.AccessTarget.Trust {
		trusted[fingerprint] = true
	}
	if len(host.Status.ObservedHostKeys) == 0 {
		line("Host keys", "none observed yet")
	}
	for _, key := range host.Status.ObservedHostKeys {
		mark := "not trusted"
		if trusted[key.Fingerprint] {
			mark = "trusted"
		}
		line("Host key", fmt.Sprintf("%s %s (%s)", sanitize.Line(key.Algorithm), sanitize.Line(key.Fingerprint), mark))
	}
	renderFacts(line, host.Facts)
	switch {
	case runsErr != nil:
		line("Recent runs", "could not be read")
	case len(runs) == 0:
		line("Recent runs", "none")
	default:
		for _, run := range runs {
			line("Run", fmt.Sprintf("%s %s", shared.ShortRunID(run.ID), sanitize.Line(run.State)))
		}
	}

	return b.String()
}

// lastCheck is when the Host was last checked, in local time, or "-".
func lastCheck(host api.Host) string {
	at := host.Status.LastObservedAt
	if at == nil || at.IsZero() {
		return "-"
	}

	return at.Local().Format("2006-01-02 15:04")
}
