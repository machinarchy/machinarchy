package bootconfig

import (
	"strings"
	"time"
)

// MinPackagesRefreshInterval is the shortest accepted package inventory
// refresh interval (ADR-070): an inventory is large and changes seldom.
const MinPackagesRefreshInterval = 6 * time.Hour

// loadPackagesRefreshInterval reads MACHINARCHY_PACKAGES_REFRESH_INTERVAL.
// Empty or 0 turns the refresh off.
func loadPackagesRefreshInterval(get getter) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_PACKAGES_REFRESH_INTERVAL"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	return parsePeriod(raw, "MACHINARCHY_PACKAGES_REFRESH_INTERVAL", MinPackagesRefreshInterval, "turns the refresh off")
}
