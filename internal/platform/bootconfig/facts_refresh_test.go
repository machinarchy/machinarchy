package bootconfig

import (
	"testing"
	"time"
)

func TestLoadFactsRefreshInterval(t *testing.T) {
	t.Parallel()
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "1h": time.Hour, " 24h ": 24 * time.Hour} {
		got, err := loadFactsRefreshInterval(func(key string, _ ...string) string {
			if key == "MACHINARCHY_FACTS_REFRESH_INTERVAL" {
				return raw
			}
			return ""
		})
		if err != nil || got != want {
			t.Errorf("interval %q = %s, %v; want %s", raw, got, err, want)
		}
	}
	for _, raw := range []string{"59m", "0s", "-1h", "daily", "24"} {
		if got, err := loadFactsRefreshInterval(func(string, ...string) string { return raw }); err == nil {
			t.Errorf("interval %q accepted as %s", raw, got)
		}
	}
}

func TestLoadFactsRefreshSSH(t *testing.T) {
	t.Parallel()
	load := func(raw string) (bool, error) {
		return loadFactsRefreshSSH(func(_ string, fallback ...string) string {
			if raw == "" {
				return fallback[0]
			}
			return raw
		})
	}
	for raw, want := range map[string]bool{"": false, "false": false, "true": true} {
		if got, err := load(raw); err != nil || got != want {
			t.Errorf("%q = %v, %v; want %v", raw, got, err, want)
		}
	}
	if _, err := load("yes please"); err == nil {
		t.Error("an invalid value was accepted")
	}
}
