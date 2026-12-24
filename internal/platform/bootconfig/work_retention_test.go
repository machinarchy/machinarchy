package bootconfig

import (
	"strings"
	"testing"
	"time"
)

func TestLoadWorkRetention(t *testing.T) {
	const day = 24 * time.Hour
	load := func(values map[string]string) (WorkRetentionConfig, error) {
		return loadWorkRetention(func(name string, _ ...string) string { return values[name] })
	}
	for name, tc := range map[string]struct {
		values map[string]string
		want   WorkRetentionConfig
	}{
		"defaults": {nil, WorkRetentionConfig{7 * day, 365 * day, 365 * day}},
		"for ever": {map[string]string{"MACHINARCHY_QUIET_CHECK_RETENTION": "0", "MACHINARCHY_RUN_RETENTION": "0", "MACHINARCHY_CHANGE_RETENTION": " 0 "}, WorkRetentionConfig{}},
		"each its own": {map[string]string{"MACHINARCHY_QUIET_CHECK_RETENTION": "24h", "MACHINARCHY_RUN_RETENTION": "48h", "MACHINARCHY_CHANGE_RETENTION": "72h"},
			WorkRetentionConfig{day, 2 * day, 3 * day}},
	} {
		if got, err := load(tc.values); err != nil || got != tc.want {
			t.Errorf("%s = %+v, %v; want %+v", name, got, err, tc.want)
		}
	}
	for _, setting := range []string{"MACHINARCHY_QUIET_CHECK_RETENTION", "MACHINARCHY_RUN_RETENTION", "MACHINARCHY_CHANGE_RETENTION"} {
		for _, raw := range []string{"23h59m", "-48h", "7d", "soon", "0.0"} {
			if _, err := load(map[string]string{setting: raw}); err == nil || !strings.Contains(err.Error(), setting) {
				t.Errorf("%s=%q = %v", setting, raw, err)
			}
		}
	}
}
