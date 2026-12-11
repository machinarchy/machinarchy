package bootconfig

import (
	"testing"
	"time"
)

func TestLoadRunOutputRetention(t *testing.T) {
	for _, tc := range []struct {
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{"", 0, false},
		{"0", 0, false},
		{"24h", 24 * time.Hour, false},
		{"720h", 720 * time.Hour, false},
		{"23h", 0, true},
		{"5m", 0, true},
		{"-24h", 0, true},
		{"soon", 0, true},
	} {
		got, err := loadRunOutputRetention(func(key string, _ ...string) string {
			if key == "MACHINARCHY_RUN_OUTPUT_RETENTION" {
				return tc.raw
			}
			return ""
		})
		if (err != nil) != tc.wantErr || got != tc.want {
			t.Errorf("retention %q = %v, %v; want %v, error=%v", tc.raw, got, err, tc.want, tc.wantErr)
		}
	}
}
