package config

import (
	"fmt"
	"strings"
	"time"
)

// MinFactsRefreshInterval is the shortest accepted fact refresh interval:
// every refresh is a stored, audited Operation.
const MinFactsRefreshInterval = time.Hour

// loadFactsRefreshInterval reads MACHINARCHY_FACTS_REFRESH_INTERVAL. Empty or
// 0 turns the refresh off.
func loadFactsRefreshInterval(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_FACTS_REFRESH_INTERVAL"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	interval, err := parseDurationBounds(raw, "MACHINARCHY_FACTS_REFRESH_INTERVAL", false)
	if err != nil {
		return 0, err
	}
	if interval < MinFactsRefreshInterval {
		return 0, fmt.Errorf("MACHINARCHY_FACTS_REFRESH_INTERVAL must be at least %s (0 turns the refresh off)", MinFactsRefreshInterval)
	}
	return interval, nil
}
