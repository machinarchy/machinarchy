package shared

import (
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/ui"
)

// ago says how long ago t was.
func Ago(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case t.IsZero():
		return "-"
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%d min ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%d h ago", int(d/time.Hour))
	}

	return fmt.Sprintf("%d days ago", int(d/(24*time.Hour)))
}

// runResultText is the RESULT column: how many hosts did what.
func RunResultText(item api.OperationSummary, style ui.Style) string {
	count := func(states ...string) int {
		n := 0
		for _, state := range states {
			n += item.Targets[state]
		}

		return n
	}
	total := 0
	for _, n := range item.Targets {
		total += n
	}
	ok, failed := count(group.StateSucceeded), count(group.StateFailed, group.StateTimedOut)
	unknown, cancelled := count(group.StateLost, group.StateInterrupted), count(group.StateCancelled)
	running := count(group.StateRunning, group.StatePending)

	var parts []string
	add := func(n int, label string) {
		if n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", n, label))
		}
	}
	add(ok, "ok")
	add(failed, "failed")
	add(unknown, "unknown")
	add(cancelled, "cancelled")
	add(running, "running")
	if len(parts) == 0 {
		return item.State
	}

	symbol := ui.SymWarn
	switch {
	case running > 0 || !TerminalOperationStates[item.State]:
		symbol = ui.SymRunning
	case ok == total:
		symbol = ui.SymOK
	case ok == 0:
		symbol = ui.SymFail
	}

	return style.Marker(symbol) + " " + strings.Join(parts, ", ")
}
