package resource

import (
	"encoding/json"
	"regexp"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
)

// Error classes of a configuration target (item provider contract §6).
const (
	// ErrorClassItemsFailed: the task ran and gave item results, and at least
	// one item did not succeed. The results are kept.
	ErrorClassItemsFailed = "items_failed"
	// ErrorClassInvalidResult: the Host's answer does not match what was asked.
	ErrorClassInvalidResult = "invalid_result"
)

var itemFingerprint = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// ConfigTaskOutcome judges the output of a task its Host reports as succeeded:
// a configuration target succeeds only when no item is failed, not_run or
// unknown (contract §6). Any other task keeps its success.
func ConfigTaskOutcome(task TaskSpec, output string) (TargetState, string) {
	apply := task.Name == agentv1.TaskConfigApply
	if !apply && task.Name != agentv1.TaskConfigObserve {
		return TargetSucceeded, ""
	}
	input, err := configv1.DecodeTaskInput(task.Input, apply)
	if err != nil {
		return TargetFailed, ErrorClassInvalidResult
	}
	items, ok := DecodeConfigResults(output, input.Items, apply)
	if !ok {
		return TargetFailed, ErrorClassInvalidResult
	}
	for _, item := range items {
		switch item.Status {
		case configv1.StatusFailed, configv1.StatusNotRun, configv1.StatusUnknown:
			return TargetFailed, ErrorClassItemsFailed
		}
	}
	return TargetSucceeded, ""
}

// DecodeConfigResults reads the output of config.apply (apply true) or
// config.observe. The Host is not trusted: the output must answer exactly the
// items asked, in order, with a status that task can give.
func DecodeConfigResults(raw string, asked []configv1.TaskItem, apply bool) ([]configv1.ItemResult, bool) {
	var output configv1.TaskOutput
	if json.Unmarshal([]byte(raw), &output) != nil || len(output.Items) != len(asked) {
		return nil, false
	}
	for i := range output.Items {
		item := &output.Items[i]
		if item.ID != asked[i].ID || item.Type != asked[i].Type ||
			(item.Fingerprint != "" && !itemFingerprint.MatchString(item.Fingerprint)) {
			return nil, false
		}
		switch item.Status {
		case configv1.StatusCompliant, configv1.StatusDrifted:
			if apply || item.Fingerprint == "" || item.Error != nil {
				return nil, false
			}
		case configv1.StatusUnchanged, configv1.StatusChanged:
			if !apply || item.Error != nil {
				return nil, false
			}
		case configv1.StatusUnknown:
			if !apply {
				return nil, false
			}
		case configv1.StatusFailed, configv1.StatusNotRun:
			if item.Error == nil {
				return nil, false
			}
		default:
			return nil, false
		}
		if item.Error != nil {
			item.Error.Class = knownItemClass(item.Error.Class)
		}
	}
	output.Bound()
	return output.Items, true
}

// knownItemClass shows a class outside the closed set as internal (item
// provider contract §5).
func knownItemClass(class configv1.ErrorClass) configv1.ErrorClass {
	switch class {
	case configv1.ClassInvalidSpec, configv1.ClassUnsupportedItem, configv1.ClassUnsupportedPlatform, configv1.ClassNotAllowed,
		configv1.ClassPermissionDenied, configv1.ClassPreconditionFailed, configv1.ClassConflict, configv1.ClassStalePlan,
		configv1.ClassSecretUnavailable, configv1.ClassInsufficientResources, configv1.ClassIOError, configv1.ClassVerificationFailed,
		configv1.ClassTimedOut, configv1.ClassCancelled, configv1.ClassInternal:
		return class
	}
	return configv1.ClassInternal
}
