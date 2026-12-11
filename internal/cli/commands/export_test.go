package commands

import (
	"time"

	"github.com/machinarchy/machinarchy/internal/cli/commands/home"
	"github.com/machinarchy/machinarchy/internal/cli/commands/hosts"
	"github.com/machinarchy/machinarchy/internal/cli/commands/shared"
)

// SetHostsAddPoll shortens the wait loop of `hosts add` for a test and
// returns a function that restores it.
func SetHostsAddPoll(interval time.Duration) func() { return hosts.SetAddPoll(interval) }

// SetRunPoll shortens how often a watched run is asked for its state and
// returns a function that restores it.
func SetRunPoll(interval time.Duration) func() {
	previous := shared.PollInterval
	shared.PollInterval = interval

	return func() { shared.PollInterval = previous }
}

// SetHomeBudget shortens the time each request of the home screen may take
// and returns a function that restores it.
func SetHomeBudget(budget time.Duration) func() { return home.SetBudget(budget) }
