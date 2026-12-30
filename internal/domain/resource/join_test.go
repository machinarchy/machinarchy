package resource

import (
	"slices"
	"testing"
	"time"
)

// A token says when an owner has to look at it (ADR-129 §1).
func TestJoinTokenWarnings(t *testing.T) {
	now := time.Date(2026, 1, 10, 12, 0, 0, 0, time.UTC)
	ago := func(d time.Duration) *time.Time { at := now.Add(-d); return &at }
	day := 24 * time.Hour
	token := JoinToken{JoinTokenSpec: JoinTokenSpec{MaxHosts: 2}, ExpiresAt: now.Add(30 * day)}
	for name, tc := range map[string]struct {
		change func(*JoinToken)
		want   []string
	}{
		"nothing":                            {func(*JoinToken) {}, nil},
		"ends within a week":                 {func(j *JoinToken) { j.ExpiresAt = now.Add(6 * day) }, []string{JoinTokenEndsSoon}},
		"full":                               {func(j *JoinToken) { j.Hosts = 2 }, []string{JoinTokenFull}},
		"has refused":                        {func(j *JoinToken) { j.Refused, j.LastRefusedAt = 1, ago(time.Hour) }, []string{JoinTokenRefused}},
		"refused long ago":                   {func(j *JoinToken) { j.Refused, j.LastRefusedAt = 1, ago(8*day) }, nil},
		"revoked":                            {func(j *JoinToken) { j.RevokedAt, j.Hosts = ago(time.Hour), 2 }, nil},
		"ended":                              {func(j *JoinToken) { j.ExpiresAt, j.Hosts = now.Add(-time.Hour), 2 }, nil},
		"ended and a server was turned away": {func(j *JoinToken) { j.ExpiresAt, j.Refused, j.LastRefusedAt = now.Add(-day), 3, ago(time.Hour) }, []string{JoinTokenRefused}},
	} {
		changed := token
		tc.change(&changed)
		if got := changed.Warnings(now); !slices.Equal(got, tc.want) {
			t.Errorf("%s: warnings = %v, want %v", name, got, tc.want)
		}
	}
}
