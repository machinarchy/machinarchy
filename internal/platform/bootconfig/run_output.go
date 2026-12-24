package bootconfig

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
// 0 keeps output forever. So does an empty setting, except on a new database,
// which has a default of its own (Config.RunOutputRetentionSet).
func loadRunOutputRetention(get func(string, ...string) string) (time.Duration, error) {
	retention, err := parseRunOutputRetention(get)
	if err != nil {
		return 0, err
	}
	if err := validateRunOutputRetention(retention); err != nil {
		return 0, err
	}
	return retention, nil
}

// parseRunOutputRetention only parses; validateRunOutputRetention applies the
// lower bound.
func parseRunOutputRetention(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_RUN_OUTPUT_RETENTION"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	return parseDurationBounds(raw, "MACHINARCHY_RUN_OUTPUT_RETENTION", false)
}

// validateRunOutputRetention rejects a nonzero retention below the minimum.
func validateRunOutputRetention(retention time.Duration) error {
	if retention != 0 && retention < MinRunOutputRetention {
		return fmt.Errorf("MACHINARCHY_RUN_OUTPUT_RETENTION must be at least %s (0 keeps output forever)", MinRunOutputRetention)
	}
	return nil
}
