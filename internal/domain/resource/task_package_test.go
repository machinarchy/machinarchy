package resource

import (
	"encoding/json"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// Only an apply with a package item gets the longer limit; a limit that was
// given stays.
func TestPackageApplyTimeout(t *testing.T) {
	input := func(itemType string) json.RawMessage {
		fingerprint := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		data, err := json.Marshal(configv1.TaskInput{FingerprintKey: make([]byte, configv1.FingerprintKeyBytes),
			Items: []configv1.TaskItem{{ID: "a", Type: itemType, Spec: json.RawMessage(`{"name":"curl"}`), Fingerprint: fingerprint}}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for name, tc := range map[string]struct {
		task TaskSpec
		want int
	}{
		"package apply": {TaskSpec{Name: agentv1.TaskConfigApply, Input: input(configv1.TypePackage)}, PackageApplyTimeoutSeconds},
		"other apply":   {TaskSpec{Name: agentv1.TaskConfigApply, Input: input(configv1.TypeDirectory)}, DefaultTaskTimeoutSeconds},
		"given":         {TaskSpec{Name: agentv1.TaskConfigApply, Input: input(configv1.TypePackage), TimeoutSeconds: 30}, 30},
		"observe":       {TaskSpec{Name: agentv1.TaskConfigObserve, Input: input(configv1.TypePackage)}, DefaultTaskTimeoutSeconds},
		"bad input":     {TaskSpec{Name: agentv1.TaskConfigApply, Input: json.RawMessage(`{`)}, DefaultTaskTimeoutSeconds},
	} {
		got, err := tc.task.Normalized()
		if err != nil || got.TimeoutSeconds != tc.want {
			t.Errorf("%s: timeout %d, %v; want %d", name, got.TimeoutSeconds, err, tc.want)
		}
	}
}
