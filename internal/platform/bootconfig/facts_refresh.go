package bootconfig

import (
	"strings"
	"time"
)

// MinFactsRefreshInterval is the shortest accepted fact refresh interval:
// every refresh is a stored, audited Operation.
const MinFactsRefreshInterval = time.Hour

// loadFactsRefreshInterval reads MACHINARCHY_FACTS_REFRESH_INTERVAL. Empty or
// 0 turns the refresh off.
func loadFactsRefreshInterval(get getter) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_FACTS_REFRESH_INTERVAL"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	return parsePeriod(raw, "MACHINARCHY_FACTS_REFRESH_INTERVAL", MinFactsRefreshInterval, "turns the refresh off")
}

// loadFactsRefreshSSH reads MACHINARCHY_FACTS_REFRESH_SSH. SSH Hosts need
// their own opt-in: refreshing one logs in to it.
func loadFactsRefreshSSH(get getter) (bool, error) {
	return boolSetting(get, "MACHINARCHY_FACTS_REFRESH_SSH", false)
}
