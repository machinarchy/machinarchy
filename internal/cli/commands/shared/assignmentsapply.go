package shared

import (
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/machinarchy/machinarchy/internal/cli/api"
	"github.com/machinarchy/machinarchy/internal/cli/sanitize"
)

// States and statuses of the apply API. As for a plan, anything else a server
// sends counts as a failure.
const (
	ApplyPending  = "pending"
	ApplyComplete = "complete"
	ApplyExpired  = "expired"

	ApplyHostPending = "pending"
	ApplyHostApplied = "applied"

	ItemUnchanged = "unchanged"
	ItemChanged   = "changed"
)

func NotFound(err error) bool {
	var apiErr *api.Error

	return errors.As(err, &apiErr) && apiErr.Status == 404
}

// writeApplyItem prints one applied item and returns the status it showed.
func WriteApplyItem(out io.Writer, item api.ConfigApplyItem) string {
	status := sanitize.Line(item.Status)
	line := fmt.Sprintf("  %s (%s)  %s", sanitize.Line(item.ID), sanitize.Line(item.Type), status)
	if item.Error != nil {
		line += ": " + sanitize.Line(item.Error.Class)
		if item.Error.Message != "" {
			line += ", " + sanitize.Line(item.Error.Message)
		}
	}
	if len(item.BlockedBy) > 0 {
		line += " (blocked by " + sanitize.Line(strings.Join(item.BlockedBy, ", ")) + ")"
	}
	if item.Status != ItemChanged && item.HostMayHaveChanged {
		line += " (the host may have changed)"
	}
	WriteLine(out, line)
	writeItemChanges(out, item.Changes, item.Truncated)

	return status
}
