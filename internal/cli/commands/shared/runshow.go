package shared

import (
	"fmt"
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/group"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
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

// maxTitleWidth keeps a list of runs readable; -o json has the whole title.
const maxTitleWidth = 60

// HiddenCommand stands for a command the caller may not see.
const HiddenCommand = "(hidden)"

// RunTitle is what a listed run ran: its template, its command, or its
// capability. It is empty when the server does not say (an older one).
func RunTitle(item api.OperationSummary) string {
	switch {
	case item.Template != nil && item.Template.Name != "":
		return sanitize.Bounded(item.Template.Name, maxTitleWidth)
	case item.Title != "":
		return sanitize.Bounded(item.Title, maxTitleWidth)
	case item.TitleHidden:
		return HiddenCommand
	case item.Task != "" && item.Task != "exec.run":
		return "--do " + sanitize.Line(item.Task)
	}

	return ""
}

// RunAsker is who asked for a listed run: a schedule, or a person, by name
// when the caller may know it.
func RunAsker(item api.OperationSummary) string {
	who := "-"
	switch {
	case item.ScheduleID != "":
		return "schedule"
	case item.CreatedByName != "":
		who = sanitize.Line(item.CreatedByName)
	case item.CreatedBy != nil && item.CreatedBy.UserID > 0:
		who = fmt.Sprintf("user %d", item.CreatedBy.UserID)
	}
	if item.CreatedBy != nil && item.CreatedBy.APITokenID > 0 {
		who += " (token)"
	}

	return who
}

// RunTook is how long a listed run took, or has taken so far. Waiting for
// approval or in the queue is not part of it.
func RunTook(now time.Time, item api.OperationSummary) string {
	switch {
	case item.StartedAt == nil:
		return "-"
	case item.FinishedAt != nil:
		return tookText(item.FinishedAt.Sub(*item.StartedAt))
	}

	return tookText(now.Sub(*item.StartedAt)) + " so far"
}

func tookText(d time.Duration) string {
	switch {
	case d < time.Second:
		return "<1 s"
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%d min %d s", int(d/time.Minute), int(d%time.Minute/time.Second))
	}

	return fmt.Sprintf("%d h %d min", int(d/time.Hour), int(d%time.Hour/time.Minute))
}

// runResultText is the RESULT column: how many hosts did what.
func RunResultText(item api.OperationSummary, style ui.Style) string {
	if item.State == "PendingApproval" {
		return style.Marker(ui.SymWarn) + " waits for approval" // nothing has started
	}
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
