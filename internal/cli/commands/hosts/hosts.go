package hosts

import (
	"strings"
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/clierr"
)

// parseLabels splits KEY=VALUE assignments from KEY- removals.
func parseLabels(args []string) (map[string]string, []string, error) {
	set := map[string]string{}
	var remove []string
	for _, arg := range args {
		if key, value, ok := strings.Cut(arg, "="); ok {
			if key = strings.TrimSpace(key); key == "" {
				return nil, nil, clierr.Usagef("label %q has an empty key", arg)
			}
			set[key] = value
			continue
		}
		if key, ok := strings.CutSuffix(arg, "-"); ok && key != "" {
			remove = append(remove, key)
			continue
		}
		return nil, nil, clierr.Usagef("label %q must be KEY=VALUE or KEY-", arg)
	}
	return set, remove, nil
}

// SetAddPoll shortens the wait loop of `hosts add` for a test and returns a
// function that restores it.
func SetAddPoll(interval time.Duration) func() {
	previous := hostsAddPoll
	hostsAddPoll = interval

	return func() { hostsAddPoll = previous }
}
