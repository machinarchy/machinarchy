package shared

import (
	"io"

	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// WriteAgentLines says what to add by hand on hosts with the agent. Every
// character of a line that cannot be seen is spelled out. command, if not empty,
// makes something to paste there that does the same.
func WriteAgentLines(out io.Writer, hosts []string, command string, lines []string) {
	if len(hosts) == 0 || len(lines) == 0 {
		return
	}
	verb, there := " have", "each of them"
	if len(hosts) == 1 {
		verb, there = " has", "it"
	}
	WriteLine(out, Summarize(hosts, 10)+verb+" the agent, so nothing here can change the list of the root service.")
	add := "Add"
	if command != "" {
		WriteLine(out, "An owner makes a command to paste on "+there+": "+command)
		add = "Or add"
	}
	WriteLine(out, add+" these lines as root to /etc/machinarchy/executor/allow on "+there+":")
	for _, line := range lines {
		WriteLine(out, "  "+sanitize.Visible(line))
	}
}
