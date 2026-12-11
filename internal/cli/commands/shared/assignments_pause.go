package shared

import (
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// pauseKind names a pause for people; a kind a newer server sends is shown as it is.
func PauseKind(kind string) string {
	switch kind {
	case "window":
		return "Maintenance window"
	case "suppression":
		return "Suppression"
	}

	return "Pause (" + sanitize.Line(kind) + ")"
}
