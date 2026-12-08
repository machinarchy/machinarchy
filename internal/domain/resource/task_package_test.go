package resource

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// Only an apply with a package or service item gets a longer limit, the
// package one when both are there; a limit that was given stays.
func TestConfigApplyTimeout(t *testing.T) {
	input := func(itemTypes ...string) json.RawMessage {
		fingerprint := "sha256:0000000000000000000000000000000000000000000000000000000000000000"
		task := configv1.TaskInput{FingerprintKey: make([]byte, configv1.FingerprintKeyBytes)}
		for i, itemType := range itemTypes {
			spec := `{"name":"curl"}`
			if itemType == configv1.TypeService {
				spec = `{"name":"app.service","state":"running"}`
			}
			task.Items = append(task.Items, configv1.TaskItem{ID: strconv.Itoa(i), Type: itemType, Spec: json.RawMessage(spec), Fingerprint: fingerprint})
		}
		data, err := json.Marshal(task)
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
		"service apply": {TaskSpec{Name: agentv1.TaskConfigApply, Input: input(configv1.TypeService)}, ServiceApplyTimeoutSeconds},
		"both":          {TaskSpec{Name: agentv1.TaskConfigApply, Input: input(configv1.TypeService, configv1.TypePackage)}, PackageApplyTimeoutSeconds},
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
