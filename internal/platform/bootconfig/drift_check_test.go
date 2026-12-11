package bootconfig

import (
	"testing"
	"time"
)

func TestLoadDriftCheckInterval(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]time.Duration{"": DefaultDriftCheckInterval, "0": 0, "1m": time.Minute, " 1h ": time.Hour} {
		got, err := loadDriftCheckInterval(func(key string, _ ...string) string {
			if key == "MACHINARCHY_DRIFT_CHECK_INTERVAL" {
				return raw
			}
			return ""
		})
		if err != nil || got != want {
			t.Errorf("interval %q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"59s", "0s", "-1m", "often", "15"} {
		if got, err := loadDriftCheckInterval(func(string, ...string) string { return raw }); err == nil {
			t.Errorf("interval %q accepted as %s", raw, got)
		}
	}
}
