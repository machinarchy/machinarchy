package shared

import (
	"fmt"
	"io"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// States and statuses of the plan API. Anything else a server sends counts as
// a failure, never as success.
const (
	PlanPending  = "pending"
	PlanComplete = "complete"
	PlanExpired  = "expired"

	PlanHostPending  = "pending"
	PlanHostObserved = "observed"

	ItemCompliant = "compliant"
	ItemDrifted   = "drifted"
	ItemNotRun    = "not_run"
	ItemConflict  = "conflict"
)

// itemInConflict reports an item that was not run only because another
// assignment manages the same target.
func ItemInConflict(item api.ConfigPlanItem) bool {
	return item.Status == ItemNotRun && item.Error != nil && item.Error.Class == ItemConflict
}

// writePlanItem prints one observed item and returns the status it showed.
func WritePlanItem(out io.Writer, item api.ConfigPlanItem) string {
	status := sanitize.Line(item.Status)
	if ItemInConflict(item) {
		status = ItemConflict
	}
	line := fmt.Sprintf("  %s (%s)  %s", sanitize.Line(item.ID), sanitize.Line(item.Type), status)
	if item.Error != nil && !ItemInConflict(item) {
		line += ": " + sanitize.Line(item.Error.Class)
		if item.Error.Message != "" {
			line += ", " + sanitize.Line(item.Error.Message)
		}
	}
	if len(item.Requires) > 0 {
		line += " (after " + sanitize.Line(strings.Join(item.Requires, ", ")) + ")"
	}
	WriteLine(out, line)
	if len(item.Dependents) > 0 {
		WriteLine(out, "      required by: "+sanitize.Line(strings.Join(item.Dependents, ", ")))
	}
	for _, c := range item.Conflicts {
		WriteLine(out, fmt.Sprintf("      also in assignment %s, item %s", sanitize.Line(c.AssignmentName), sanitize.Line(c.OtherItemID)))
	}
	writeItemChanges(out, item.Changes, item.Truncated)

	return status
}

func writeItemChanges(out io.Writer, changes []api.ConfigItemChange, truncated bool) {
	for _, c := range changes {
		WriteLine(out, fmt.Sprintf("      %s: %s -> %s", sanitize.Line(c.Property),
			ValueOrDash(sanitize.Line(c.From)), ValueOrDash(sanitize.Line(c.To))))
	}
	if truncated {
		WriteLine(out, "      (some details were cut)")
	}
}
