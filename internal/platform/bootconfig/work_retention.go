package bootconfig

import (
	"fmt"
	"strings"
	"time"
)

// MinWorkRetention is the shortest accepted age at which finished work is
// deleted: a compliance report reads the checks of the last 24 hours (ADR-093
// §3), and a typo must not delete history within minutes.
const MinWorkRetention = 24 * time.Hour

// WorkRetentionConfig says how long finished work is kept (ADR-119); 0 keeps
// it for ever.
type WorkRetentionConfig struct {
	// QuietChecks are drift checks that found nothing, and refused ones.
	QuietChecks time.Duration
	// Runs are finished runs that belong to no plan, rollout or workflow run.
	Runs time.Duration
	// Changes are applies, rollouts, workflow runs, plans a person asked for,
	// and drift checks that found something.
	Changes time.Duration
}

func loadWorkRetention(get func(string, ...string) string) (WorkRetentionConfig, error) {
	var cfg WorkRetentionConfig
	for _, setting := range []struct {
		name     string
		fallback time.Duration
		into     *time.Duration
	}{
		{"MACHINARCHY_QUIET_CHECK_RETENTION", 7 * 24 * time.Hour, &cfg.QuietChecks},
		{"MACHINARCHY_RUN_RETENTION", 365 * 24 * time.Hour, &cfg.Runs},
		{"MACHINARCHY_CHANGE_RETENTION", 365 * 24 * time.Hour, &cfg.Changes},
	} {
		raw := strings.TrimSpace(get(setting.name))
		switch raw {
		case "":
			*setting.into = setting.fallback
			continue
		case "0":
			continue
		}
		age, err := parseDurationBounds(raw, setting.name, false)
		if err != nil {
			return WorkRetentionConfig{}, err
		}
		if age < MinWorkRetention {
			return WorkRetentionConfig{}, fmt.Errorf("%s must be at least %s (0 keeps everything)", setting.name, MinWorkRetention)
		}
		*setting.into = age
	}
	return cfg, nil
}
