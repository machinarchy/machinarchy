package bootconfig

import (
	"fmt"
	"strings"
	"time"
)

// MinPackagesRefreshInterval is the shortest accepted package inventory
// refresh interval (ADR-070): an inventory is large and changes seldom.
const MinPackagesRefreshInterval = 6 * time.Hour

// loadPackagesRefreshInterval reads MACHINARCHY_PACKAGES_REFRESH_INTERVAL.
// Empty or 0 turns the refresh off.
func loadPackagesRefreshInterval(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_PACKAGES_REFRESH_INTERVAL"))
	if raw == "" || raw == "0" {
		return 0, nil
	}
	interval, err := parseDurationBounds(raw, "MACHINARCHY_PACKAGES_REFRESH_INTERVAL", false)
	if err != nil {
		return 0, err
	}
	if interval < MinPackagesRefreshInterval {
		return 0, fmt.Errorf("MACHINARCHY_PACKAGES_REFRESH_INTERVAL must be at least %s (0 turns the refresh off)", MinPackagesRefreshInterval)
	}
	return interval, nil
}
