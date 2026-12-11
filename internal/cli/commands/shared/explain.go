package shared

import (
	"fmt"
	"io"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

func ExplainActor(a api.PlanActor) string {
	switch {
	case a.APITokenID != 0:
		return fmt.Sprintf("user %d with API token %d", a.UserID, a.APITokenID)
	case a.UserID != 0:
		return fmt.Sprintf("user %d", a.UserID)
	}

	return "the server"
}

// writeAuditLines prints one line per audit event.
func WriteAuditLines(out io.Writer, events []api.AuditEvent) {
	for _, event := range events {
		actor := sanitize.Line(event.ActorUsername)
		if actor == "" {
			actor = ExplainActor(api.PlanActor{UserID: event.ActorUserID, APITokenID: event.ActorTokenID})
		}
		WriteLine(out, fmt.Sprintf("  %s  %s  %s  by %s", ScheduleTime(event.OccurredAt),
			sanitize.Line(event.Action), sanitize.Line(event.Outcome), actor))
	}
}
