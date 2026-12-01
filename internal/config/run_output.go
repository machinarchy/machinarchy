package config

import (
	"fmt"
	"strings"
	"time"
)

// MinRunOutputRetention is the shortest accepted run output retention
// (ADR-066): output is gone for good once swept, so a typo must not erase
// it within minutes.
const MinRunOutputRetention = 24 * time.Hour

// loadRunOutputRetention reads MACHINARCHY_RUN_OUTPUT_RETENTION (ADR-066).
// Empty or 0 keeps output forever, the behavior before the setting existed.
func loadRunOutputRetention(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_RUN_OUTPUT_RETENTION"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	retention, err := parseDurationBounds(raw, "MACHINARCHY_RUN_OUTPUT_RETENTION", false)
	if err != nil {
		return 0, err
	}
	if retention < MinRunOutputRetention {
		return 0, fmt.Errorf("MACHINARCHY_RUN_OUTPUT_RETENTION must be at least %s (0 keeps output forever)", MinRunOutputRetention)
	}
	return retention, nil
}
