package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain/resource"
)

func TestForwardsPrivileged(t *testing.T) {
	for version, want := range map[string]bool{
		"0.3.0": false, "v0.3.9": false, "v0.1.0": false,
		"0.4.0": true, "v0.4.1": true, "v0.10.0": true, "1.0.0": true,
		"": true, "dev": true,
	} {
		if got := forwardsPrivileged(resource.TaskSpec{Name: agentv1.TaskExecutorProbe}, version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}

func TestForwardsConfigurationTasks(t *testing.T) {
	for _, task := range []string{agentv1.TaskConfigObserve, agentv1.TaskConfigApply} {
		for version, want := range map[string]bool{"0.4.0": false, "v0.5.9": false, "0.6.0": true, "1.0.0": true, "dev": true} {
			if got := forwardsPrivileged(resource.TaskSpec{Name: task, Input: configInput(task, `"content":"x"`)}, version); got != want {
				t.Errorf("%s %q: %v, want %v", task, version, got, want)
			}
		}
	}
}

func configInput(task, content string) json.RawMessage {
	fingerprint := ""
	if task == agentv1.TaskConfigApply {
		fingerprint = `,"fingerprint":"sha256:` + strings.Repeat("0", 64) + `"`
	}
	return json.RawMessage(`{"fingerprintKey":"` + strings.Repeat("A", 43) + `=","items":[{"id":"k","type":"file","spec":{"path":"/etc/k",` + content + `}` + fingerprint + `}]}`)
}

// An agent older than secret delivery would reject the bindings.
func TestForwardsSecretConfigurationTasks(t *testing.T) {
	task := resource.TaskSpec{Name: agentv1.TaskConfigObserve,
		Input: configInput(agentv1.TaskConfigObserve, `"contentFrom":{"secret":{"id":"3f1c2b9a-1111-4222-8333-444455556666","version":1}}`)}
	for version, want := range map[string]bool{"0.6.0": false, "v0.6.9": false, "0.7.0": true, "1.0.0": true, "dev": true} {
		if got := forwardsPrivileged(task, version); got != want {
			t.Errorf("%q: %v, want %v", version, got, want)
		}
	}
}
