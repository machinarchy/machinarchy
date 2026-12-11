package bootconfig

import (
	"testing"
	"time"
)

func TestLoadFactsHistoryRetention(t *testing.T) {
	for raw, want := range map[string]time.Duration{"": 0, "0": 0, "24h": 24 * time.Hour, "2160h": 90 * 24 * time.Hour} {
		got, err := loadFactsHistoryRetention(func(string, ...string) string { return raw })
		if err != nil || got != want {
			t.Errorf("%q = %v, %v; want %v", raw, got, err, want)
		}
	}
	for _, raw := range []string{"23h", "-24h", "90d", "soon"} {
		if _, err := loadFactsHistoryRetention(func(string, ...string) string { return raw }); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}
