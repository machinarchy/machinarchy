package shared

import (
	"fmt"
	"io"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// writeAuditLines prints one line per audit event.
func WriteAuditLines(out io.Writer, people *People, events []api.AuditEvent) {
	for _, event := range events {
		actor := sanitize.Line(event.ActorUsername)
		if actor == "" {
			actor = people.Actor(api.PlanActor{UserID: event.ActorUserID, APITokenID: event.ActorTokenID})
		}
		WriteLine(out, fmt.Sprintf("  %s  %s  %s  by %s", LocalTime(event.OccurredAt),
			sanitize.Line(event.Action), sanitize.Line(event.Outcome), actor))
	}
}
