package bootconfig

import (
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
func loadRunOutputRetention(get getter) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_RUN_OUTPUT_RETENTION"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	return parsePeriod(raw, "MACHINARCHY_RUN_OUTPUT_RETENTION", MinRunOutputRetention, "keeps output forever")
}
