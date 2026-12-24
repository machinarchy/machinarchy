package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/machinarchy/machinarchy-agent/protocol/agentv1"

	"github.com/machinarchy/machinarchy/internal/domain"
)

// TaskExecutorPrepare installs, updates or removes the root executor service of
// an SSH Host with a login that has sudo (ADR-075 §4.4).
const TaskExecutorPrepare = "executor.prepare"

const (
	defaultPrepareTimeoutSeconds = 300
	maxPrepareTimeoutSeconds     = 900
	maxPrepareAllow              = 32
)

// PrepareInput is the input of executor.prepare.
type PrepareInput struct {
	// Profile is the Access Profile whose login has sudo. It is used for this
	// task only and is not the Host's own profile.
	Profile ID `json:"profile"`
	// Allow replaces the root executor's allow list with these task names. It
	// must be given, empty to allow nothing, unless Remove is set.
	Allow []string `json:"allow"`
	// Remove uninstalls the root executor.
	Remove bool `json:"remove,omitempty"`
}

// PrepareInput returns the input of an executor.prepare task.
func (t TaskSpec) PrepareInput() (PrepareInput, error) {
	if t.Name != TaskExecutorPrepare {
		return PrepareInput{}, fmt.Errorf("%w: not an %s task", ErrInvalidResource, TaskExecutorPrepare)
	}
	return decodePrepareInput(t.Input)
}

// decodePrepareInput checks the input and sorts the allow list. The names reach
// a root-owned file, so only task names pass.
func decodePrepareInput(raw json.RawMessage) (PrepareInput, error) {
	var input PrepareInput
	invalid := func(why string) (PrepareInput, error) {
		return PrepareInput{}, fmt.Errorf("%w: %s %s", ErrInvalidResource, TaskExecutorPrepare, why)
	}
	const shape = "input must be an object with profile and either allow or remove"
	if len(raw) > MaxTaskInputBytes {
		return invalid(shape)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return invalid(shape)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return invalid(shape)
	}
	if input.Profile.Validate() != nil {
		return invalid("needs the ID of the Access Profile with sudo")
	}
	switch {
	case input.Remove && len(input.Allow) > 0:
		return invalid("takes no allow list with remove")
	case !input.Remove && input.Allow == nil:
		return invalid("needs an allow list; give an empty one to allow nothing")
	case len(input.Allow) > maxPrepareAllow:
		return invalid(fmt.Sprintf("allows at most %d tasks", maxPrepareAllow))
	}
	for _, name := range input.Allow {
		if !validTaskName(name) || name == TaskExecutorPrepare {
			if err := refuseConfigNames([]string{name}); err != nil {
				return PrepareInput{}, err
			}
			return invalid("allow list holds something that is not a task name")
		}
	}
	input.Allow = append([]string{}, input.Allow...)
	slices.Sort(input.Allow)
	input.Allow = slices.Compact(input.Allow)
	return input, nil
}

// refuseConfigNames refuses an allow list with a configuration task: a Host
// allows those per item, so the name alone would allow nothing (ADR-121 §4).
func refuseConfigNames(allow []string) error {
	for _, line := range allow {
		name, _, _ := strings.Cut(line, " ")
		if name == agentv1.TaskConfigObserve || name == agentv1.TaskConfigApply {
			return fmt.Errorf("%w: %s cannot allow %s: a host allows it for each item, with lines of its own; add those that `machinarchy assignments allow-list NAME` prints on the host",
				ErrInvalidResource, TaskExecutorPrepare, name)
		}
	}
	return nil
}

// ExecutorPrepareAuditor records what is about to be written to a Host as
// root. The change is not made when it cannot be recorded.
type ExecutorPrepareAuditor interface {
	AuditExecutorPrepare(ctx context.Context, workspaceID domain.WorkspaceID, hostID ID, details map[string]string) error
}
