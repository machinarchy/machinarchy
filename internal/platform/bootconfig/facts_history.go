package bootconfig

import (
	"fmt"
	"strings"
	"time"
)

// MinFactsHistoryRetention is the shortest accepted age at which fact history
// is pruned.
const MinFactsHistoryRetention = 24 * time.Hour

// loadFactsHistoryRetention reads MACHINARCHY_FACTS_HISTORY_RETENTION. Empty
// or 0 prunes nothing by age; the bound per Host applies either way.
func loadFactsHistoryRetention(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_FACTS_HISTORY_RETENTION"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	retention, err := parseDurationBounds(raw, "MACHINARCHY_FACTS_HISTORY_RETENTION", false)
	if err != nil {
		return 0, err
	}
	if retention < MinFactsHistoryRetention {
		return 0, fmt.Errorf("MACHINARCHY_FACTS_HISTORY_RETENTION must be at least %s (0 turns age pruning off)", MinFactsHistoryRetention)
	}
	return retention, nil
}
