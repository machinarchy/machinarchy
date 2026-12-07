package agent

import (
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
)

func TestForwardsPrivileged(t *testing.T) {
	for version, want := range map[string]bool{
		"0.3.0": false, "v0.3.9": false, "v0.1.0": false,
		"0.4.0": true, "v0.4.1": true, "v0.10.0": true, "1.0.0": true,
		"": true, "dev": true,
	} {
		if got := forwardsPrivileged(agentv1.TaskExecutorProbe, version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}

func TestForwardsConfigurationTasks(t *testing.T) {
	for _, task := range []string{agentv1.TaskConfigObserve, agentv1.TaskConfigApply} {
		for version, want := range map[string]bool{"0.4.0": false, "v0.5.9": false, "0.6.0": true, "1.0.0": true, "dev": true} {
			if got := forwardsPrivileged(task, version); got != want {
				t.Errorf("%s %q: %v, want %v", task, version, got, want)
			}
		}
	}
}
