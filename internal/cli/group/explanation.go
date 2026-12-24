package group

import (
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// Explanation is what the server says about an error code. An older server
// sends none.
type Explanation struct {
	Summary string `json:"summary" yaml:"summary"`
	Ran     string `json:"ran,omitempty" yaml:"ran,omitempty"`
	Why     string `json:"why" yaml:"why"`
	Next    string `json:"next" yaml:"next"`
	Command string `json:"command,omitempty" yaml:"command,omitempty"`
}

// Text returns the lines to show below a code: what happened and why, whether
// the task ran, and the next step.
func (e *Explanation) Text() []string {
	if e == nil {
		return nil
	}
	var out []string
	if said := strings.TrimSpace(sanitize.Line(e.Summary) + " " + sanitize.Line(e.Why)); said != "" {
		out = append(out, said)
	}
	switch e.Ran {
	case "":
	case "no":
		out = append(out, "Ran: no, it did not start")
	case "unknown":
		out = append(out, "Ran: unknown, it may have run")
	default:
		out = append(out, "Ran: "+sanitize.Line(e.Ran))
	}
	if e.Next != "" {
		out = append(out, "Next: "+sanitize.Line(e.Next))
	}
	return out
}

// CommandLine is the command of the next step, "" when there is none. It is
// shown on a line of its own and never broken.
func (e *Explanation) CommandLine() string {
	if e == nil {
		return ""
	}
	return sanitize.Line(e.Command)
}
