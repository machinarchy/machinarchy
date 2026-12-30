package bootconfig

import (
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
func loadDriftCheckInterval(get getter) (time.Duration, error) {
	raw := strings.TrimSpace(get("MACHINARCHY_DRIFT_CHECK_INTERVAL"))
	switch raw {
	case "":
		return DefaultDriftCheckInterval, nil
	case "0":
		return 0, nil
	}
	return parsePeriod(raw, "MACHINARCHY_DRIFT_CHECK_INTERVAL", MinDriftCheckInterval, "turns the checks off")
}
