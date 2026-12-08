package resource

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

func TestConfigTaskOutcome(t *testing.T) {
	fingerprint := "sha256:" + strings.Repeat("a", 64)
	task := func(name string) TaskSpec {
		item := configv1.TaskItem{ID: "motd", Type: configv1.TypeFile, Spec: json.RawMessage(`{"path":"/etc/motd","content":"x"}`)}
		if name == agentv1.TaskConfigApply {
			item.Fingerprint = fingerprint
		}
		input, err := json.Marshal(configv1.TaskInput{FingerprintKey: make([]byte, configv1.FingerprintKeyBytes), Items: []configv1.TaskItem{item}})
		if err != nil {
			t.Fatal(err)
		}
		return TaskSpec{Name: name, Input: input}
	}
	output := func(status, extra string) string {
		return `{"items":[{"id":"motd","type":"file","status":"` + status + `"` + extra + `}]}`
	}
	stale := `,"error":{"class":"stale_plan"}`
	for _, c := range []struct {
		name, task, output string
		state              TargetState
		class              string
	}{
		{"changed", agentv1.TaskConfigApply, output("changed", ""), TargetSucceeded, ""},
		{"unchanged", agentv1.TaskConfigApply, output("unchanged", ""), TargetSucceeded, ""},
		{"drift is not a failure", agentv1.TaskConfigObserve, output("drifted", `,"fingerprint":"`+fingerprint+`"`), TargetSucceeded, ""},
		{"stale plan", agentv1.TaskConfigApply, output("failed", stale), TargetFailed, ErrorClassItemsFailed},
		{"not run", agentv1.TaskConfigApply, output("not_run", `,"error":{"class":"cancelled"}`), TargetFailed, ErrorClassItemsFailed},
		{"unknown", agentv1.TaskConfigApply, output("unknown", ""), TargetFailed, ErrorClassItemsFailed},
		{"failed observation", agentv1.TaskConfigObserve, output("failed", stale), TargetFailed, ErrorClassItemsFailed},
		// The Host is not trusted: none of these answers what was asked.
		{"empty output", agentv1.TaskConfigApply, "", TargetFailed, ErrorClassInvalidResult},
		{"no items", agentv1.TaskConfigApply, `{"items":[]}`, TargetFailed, ErrorClassInvalidResult},
		{"another item", agentv1.TaskConfigApply, strings.Replace(output("changed", ""), "motd", "other", 1), TargetFailed, ErrorClassInvalidResult},
		{"an observe status", agentv1.TaskConfigApply, output("compliant", `,"fingerprint":"`+fingerprint+`"`), TargetFailed, ErrorClassInvalidResult},
		{"an apply status", agentv1.TaskConfigObserve, output("changed", ""), TargetFailed, ErrorClassInvalidResult},
		{"success with an error", agentv1.TaskConfigApply, output("changed", stale), TargetFailed, ErrorClassInvalidResult},
		{"failure without an error", agentv1.TaskConfigApply, output("failed", ""), TargetFailed, ErrorClassInvalidResult},
		{"any other task", "runtime.info", "anything", TargetSucceeded, ""},
	} {
		spec := TaskSpec{Name: c.task}
		if c.task == agentv1.TaskConfigApply || c.task == agentv1.TaskConfigObserve {
			spec = task(c.task)
		}
		if state, class := ConfigTaskOutcome(spec, c.output); state != c.state || class != c.class {
			t.Errorf("%s: %s %q, want %s %q", c.name, state, class, c.state, c.class)
		}
	}
}
