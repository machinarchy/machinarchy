package bootconfig

import (
	"strings"
	"time"
)

// MinFactsHistoryRetention is the shortest accepted age at which fact history
// is pruned.
const MinFactsHistoryRetention = 24 * time.Hour

// loadFactsHistoryRetention reads MACHINARCHY_FACTS_HISTORY_RETENTION. Empty
// or 0 prunes nothing by age; the bound per Host applies either way.
func loadFactsHistoryRetention(get getter) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_FACTS_HISTORY_RETENTION"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	return parsePeriod(raw, "MACHINARCHY_FACTS_HISTORY_RETENTION", MinFactsHistoryRetention, "turns age pruning off")
}
