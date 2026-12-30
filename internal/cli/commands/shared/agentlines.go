package shared

import (
	"io"

	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// WriteAgentLines says what to add by hand on hosts with the agent. Every
// character of a line that cannot be seen is spelled out.
func WriteAgentLines(out io.Writer, hosts, lines []string) {
	if len(hosts) == 0 || len(lines) == 0 {
		return
	}
	verb, there := " have", "each of them"
	if len(hosts) == 1 {
		verb, there = " has", "it"
	}
	WriteLine(out, Summarize(hosts, 10)+verb+" the agent, which hosts prepare does not change. Add these lines as root to /etc/machinarchy/executor/allow on "+there+":")
	for _, line := range lines {
		WriteLine(out, "  "+sanitize.Visible(line))
	}
}
