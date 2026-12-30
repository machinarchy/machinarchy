package resource

import (
	"slices"
	"testing"
	"time"
)

// A token is warned about in the last quarter of its own life, at most seven
// days before its end.
func TestAJoinTokenEndsSoonInTheLastQuarterOfItsLife(t *testing.T) {
	made := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	day := 24 * time.Hour
	for _, tc := range []struct {
		life, left time.Duration
		want       bool
	}{
		{day, day, false},
		{day, 7 * time.Hour, false},
		{day, 6*time.Hour - time.Second, true},
		{8 * day, 3 * day, false},
		{8 * day, 2*day - time.Second, true},
		{90 * day, 8 * day, false},
		{90 * day, 7*day - time.Second, true},
	} {
		token := JoinToken{CreatedAt: made, ExpiresAt: made.Add(tc.life), MaxHosts: 5}
		got := slices.Contains(token.Warnings(token.ExpiresAt.Add(-tc.left)), JoinTokenEndsSoon)
		if got != tc.want {
			t.Errorf("life %s with %s left: ends soon = %v, want %v", tc.life, tc.left, got, tc.want)
		}
	}
}
