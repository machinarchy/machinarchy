package shared

import (
	"fmt"
	"strings"
	"time"
	"unicode"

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

// runHosts counts the hosts of a run by what came of them.
type runHosts struct{ ok, failed, unknown, cancelled, running, total int }

func hostsOfRun(item api.OperationSummary) runHosts {
	count := func(states ...string) int {
		n := 0
		for _, state := range states {
			n += item.Targets[state]
		}

		return n
	}
	hosts := runHosts{ok: count(group.StateSucceeded), failed: count(group.StateFailed, group.StateTimedOut),
		unknown: count(group.StateLost, group.StateInterrupted), cancelled: count(group.StateCancelled),
		running: count(group.StateRunning, group.StatePending)}
	for _, n := range item.Targets {
		hosts.total += n
	}

	return hosts
}

// What an approval decision reads as when nothing ran because of it.
const (
	decisionRejected = "rejected"
	decisionExpired  = "expired"
)

// neverApproved says, for a list, that a run did not start because somebody
// rejected it or nobody decided in time. It is empty for any other run.
func neverApproved(decision string) string {
	switch decision {
	case decisionRejected:
		return "rejected"
	case decisionExpired:
		return "not decided in time"
	}

	return ""
}

// nothingRan is neverApproved for the page of one run.
func nothingRan(op *api.Operation) string {
	if op.Status.Approval == nil {
		return ""
	}
	switch op.Status.Approval.Decision {
	case decisionRejected:
		return "Rejected: nothing ran."
	case decisionExpired:
		return "Nobody decided in time: nothing ran."
	}

	return ""
}

// runResultWords says how many hosts did what, or what the run waits for, in
// plain words.
func runResultWords(item api.OperationSummary) string {
	if item.State == "PendingApproval" {
		return "waits for approval" // nothing has started
	}
	if words := neverApproved(item.ApprovalDecision); words != "" {
		return words
	}
	hosts := hostsOfRun(item)
	var parts []string
	for _, part := range []struct {
		n     int
		label string
	}{{hosts.ok, "ok"}, {hosts.failed, "failed"}, {hosts.unknown, "unknown"}, {hosts.cancelled, "cancelled"}, {hosts.running, "running"}} {
		if part.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", part.n, part.label))
		}
	}
	if len(parts) > 0 {
		return strings.Join(parts, ", ")
	}
	// A state is written as PartiallySucceeded.
	var words strings.Builder
	for i, r := range sanitize.Line(item.State) {
		if i > 0 && unicode.IsUpper(r) {
			words.WriteByte(' ')
		}
		words.WriteRune(unicode.ToLower(r))
	}

	return words.String()
}

// RunResultText is the RESULT column: a symbol and the words.
func RunResultText(item api.OperationSummary, style ui.Style) string {
	hosts := hostsOfRun(item)
	symbol := ui.SymWarn
	switch {
	case item.State == "PendingApproval":
	case hosts.total == 0, neverApproved(item.ApprovalDecision) != "": // neither good nor bad
		return runResultWords(item)
	case hosts.running > 0 || !TerminalOperationStates[item.State]:
		symbol = ui.SymRunning
	case hosts.ok == hosts.total:
		symbol = ui.SymOK
	case hosts.ok == 0:
		symbol = ui.SymFail
	}

	return style.Marker(symbol) + " " + runResultWords(item)
}
