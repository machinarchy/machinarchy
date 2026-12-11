package bootconfig

import (
	"fmt"
	"strings"
	"time"
)

const (
	// DefaultDriftCheckInterval is how often every config assignment in detect
	// mode is observed again (decision D6: about 500 Hosts per installation).
	DefaultDriftCheckInterval = 15 * time.Minute
	// MinDriftCheckInterval is the shortest accepted drift check interval:
	// every check is a stored, audited plan with its Operations.
	MinDriftCheckInterval = time.Minute
)

// loadDriftCheckInterval reads MACHINARCHY_DRIFT_CHECK_INTERVAL. Empty takes
// the default; 0 turns the checks off.
func loadDriftCheckInterval(get func(string, ...string) string) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_DRIFT_CHECK_INTERVAL"))
	switch raw {
	case "":
		return DefaultDriftCheckInterval, nil
	case "0":
		return 0, nil
	}
	interval, err := parseDurationBounds(raw, "MACHINARCHY_DRIFT_CHECK_INTERVAL", false)
	if err != nil {
		return 0, err
	}
	if interval < MinDriftCheckInterval {
		return 0, fmt.Errorf("MACHINARCHY_DRIFT_CHECK_INTERVAL must be at least %s (0 turns the checks off)", MinDriftCheckInterval)
	}
	return interval, nil
}
