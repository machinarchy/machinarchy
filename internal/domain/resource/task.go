package resource

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	agentv1 "github.com/machinarchy/machinarchy-agent/protocol/agentv1"
	"github.com/machinarchy/machinarchy-agent/protocol/configv1"
	"github.com/machinarchy/machinarchy/internal/domain"
)

// TaskExecRun runs a program over SSH; its input is ExecRunInput. Every other
// task name is an agent capability (ADR-081).
const TaskExecRun = "exec.run"

// Bounds of a task.
const (
	MaxTaskInputBytes         = 16 << 10
	MaxTaskTimeoutSeconds     = 3600 // agentv1.MaxOperationTimeout
	DefaultTaskTimeoutSeconds = 60
	// PackageApplyTimeoutSeconds is the default of a config.apply that carries
	// a package item: an install often needs more than a minute (agent
	// ADR-0011).
	PackageApplyTimeoutSeconds = 900
	// ServiceApplyTimeoutSeconds is the default of a config.apply that carries
	// a service item: systemd lets one start or stop job take 90 seconds, and
	// a started job is waited for (agent ADR-0012 D8).
	ServiceApplyTimeoutSeconds = 300
	MaxRunConcurrency          = 20
	// MaxDetachedRunConcurrency is the most hosts a detached run works on at
	// once: a detached target holds its place until it is final, and a run has
	// at most MaxOperationTargets hosts.
	MaxDetachedRunConcurrency = 200
	maxTaskNameLength         = 64
	// maxExecInputBytes bounds the JSON of exec.run before it is decoded:
	// JSON escaping makes it longer than the arguments it holds.
	maxExecInputBytes = 8 * MaxOperationArgvBytes
)

// reservedTaskPrefixes hold names only the task table may define, so a name
// under them is never taken for an unknown agent capability.
var reservedTaskPrefixes = []string{"exec.", "config.", "executor."}

// TaskSpec is what an Operation does on every target.
type TaskSpec struct {
	// Name is exec.run or a capability, e.g. service.status.
	Name string `json:"name"`
	// Input is the task's JSON input ({} when it takes none).
	Input json.RawMessage `json:"input,omitempty" swaggertype:"object"`
	// TimeoutSeconds is the time allowed on each target.
	TimeoutSeconds int `json:"timeoutSeconds"`
}

// ExecRunInput is the input of exec.run.
type ExecRunInput struct {
	Argv []string `json:"argv,omitempty"`
	// Detach runs the command under a supervisor on each host and ends the
	// SSH session right after the launch (AUDIT/10b §1). The timeout may
	// then be up to MaxDetachedTimeoutSeconds; attached runs keep
	// MaxAttachedTimeoutSeconds.
	Detach bool `json:"detach,omitempty"`
}

// TaskDefinition holds every rule of a task (ADR-081 §2). Submission,
// schedules, redaction and execution ask it instead of branching on a name.
type TaskDefinition struct {
	// Connectors the task runs on; the first decides what a refusal says.
	Connectors []ConnectorKind
	// Command says the task is a program run over SSH, with an ExecRunInput.
	Command bool
	// ExecutionPolicy says the execution setting and allow list apply.
	ExecutionPolicy bool
	// ReadOnly tasks are not held by the approval target count.
	ReadOnly bool
	// Privileged tasks run only in the Host's root executor service
	// (ADR-075 §4). It is a property of the name, never of the input.
	Privileged bool
	// DefaultTimeoutSeconds is used when none is given; 0 requires one.
	DefaultTimeoutSeconds int
	MaxTimeoutSeconds     int
	// MaxDetachedTimeoutSeconds replaces the maximum for a detached command.
	MaxDetachedTimeoutSeconds int
	// Concurrency says the Operation must set one; otherwise it must not.
	Concurrency bool
	// Retry says an attached Operation may be marked for retry.
	Retry bool
	// Elevation tasks log in with an Access Profile named in their input, not
	// the Host's own. The controller makes them from a look for an owner, a
	// second owner always approves them and they cannot be scheduled (ADR-133).
	Elevation bool
	// Internal tasks are created by the controller only: no submission or
	// schedule may name one (ADR-081 §2).
	Internal bool
	// OwnerOnly tasks are started by an owner and cannot be scheduled.
	OwnerOnly bool
	// ConfigItems says the input is a configv1.TaskInput.
	ConfigItems bool
}

func capabilityDefinition(readOnly bool, connectors ...ConnectorKind) TaskDefinition {
	return TaskDefinition{Connectors: connectors, ReadOnly: readOnly,
		DefaultTimeoutSeconds: DefaultTaskTimeoutSeconds, MaxTimeoutSeconds: MaxTaskTimeoutSeconds}
}

// taskDefinition returns the table entry of a task name. A name without an
// entry is an agent capability that changes things: the agent decides what
// exists.
func taskDefinition(name string) (TaskDefinition, error) {
	switch name {
	case TaskExecRun:
		return TaskDefinition{Connectors: []ConnectorKind{ConnectorSSH}, Command: true, ExecutionPolicy: true,
			MaxTimeoutSeconds: MaxAttachedTimeoutSeconds, MaxDetachedTimeoutSeconds: MaxDetachedTimeoutSeconds,
			Concurrency: true, Retry: true}, nil
	case agentv1.CapabilitySystemFacts:
		// Also on SSH hosts, through the uploaded executor.
		return capabilityDefinition(true, ConnectorAgent, ConnectorSSH), nil
	case agentv1.CapabilityRuntimeInfo, agentv1.CapabilityServiceStatus, agentv1.CapabilitySystemPackages:
		return capabilityDefinition(true, ConnectorAgent), nil
	case agentv1.CapabilityServiceControl:
		return capabilityDefinition(false, ConnectorAgent), nil
	case agentv1.TaskExecutorProbe:
		// Writes a root-owned file, so it counts for approval.
		definition := capabilityDefinition(false, ConnectorAgent, ConnectorSSH)
		definition.Privileged = true
		return definition, nil
	case agentv1.TaskConfigObserve, agentv1.TaskConfigApply:
		// The Host's allow list also scopes what they may touch (ADR-078 §2).
		definition := capabilityDefinition(name == agentv1.TaskConfigObserve, ConnectorAgent, ConnectorSSH)
		definition.Privileged, definition.Internal, definition.ConfigItems = true, true, true
		return definition, nil
	case TaskExecutorLook:
		definition := capabilityDefinition(true, ConnectorSSH)
		definition.OwnerOnly = true
		return definition, nil
	case TaskExecutorPrepare:
		return TaskDefinition{Connectors: []ConnectorKind{ConnectorSSH}, Elevation: true, Internal: true, OwnerOnly: true,
			DefaultTimeoutSeconds: defaultPrepareTimeoutSeconds, MaxTimeoutSeconds: maxPrepareTimeoutSeconds}, nil
	}
	if !validTaskName(name) {
		return TaskDefinition{}, fmt.Errorf("%w: task name must be lowercase words joined by dots, e.g. service.status", ErrInvalidResource)
	}
	for _, prefix := range reservedTaskPrefixes {
		if strings.HasPrefix(name, prefix) {
			return TaskDefinition{}, fmt.Errorf("%w: unknown task %s: names under %q are reserved", ErrInvalidResource, name, prefix)
		}
	}
	return capabilityDefinition(false, ConnectorAgent), nil
}

func validTaskName(name string) bool {
	if name == "" || len(name) > maxTaskNameLength || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") {
		return false
	}
	for _, r := range name {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.' && r != '_' {
			return false
		}
	}
	return true
}

// Privileged says the task runs only in the Host's root executor service.
func (t TaskSpec) Privileged() bool {
	definition, err := t.Definition()
	return err == nil && definition.Privileged
}

// Definition returns the rules of the task.
func (t TaskSpec) Definition() (TaskDefinition, error) { return taskDefinition(t.Name) }

// ExecTask builds an exec.run task. The arguments are checked when the
// Operation or schedule is built.
func ExecTask(argv []string, detach bool, timeoutSeconds int) TaskSpec {
	input, err := json.Marshal(ExecRunInput{Argv: argv, Detach: detach})
	if err != nil {
		input = nil // unreachable for strings and a bool; validation refuses it
	}
	return TaskSpec{Name: TaskExecRun, Input: input, TimeoutSeconds: timeoutSeconds}
}

// Command returns the input of a command task; false for any other task or an
// input that does not decode.
func (t TaskSpec) Command() (ExecRunInput, bool) {
	definition, err := t.Definition()
	if err != nil || !definition.Command {
		return ExecRunInput{}, false
	}
	input, err := decodeExecInput(t.Input)
	return input, err == nil
}

// IsCommand says the task is a program run over SSH.
func (t TaskSpec) IsCommand() bool {
	definition, err := t.Definition()
	return err == nil && definition.Command
}

// Argv is the command line of a command task, nil for any other.
func (t TaskSpec) Argv() []string {
	input, _ := t.Command()
	return input.Argv
}

// Detached says the task runs without a held connection.
func (t TaskSpec) Detached() bool {
	input, _ := t.Command()
	return input.Detach
}

// MaxConcurrency is the most hosts the task may work on at once.
func (t TaskSpec) MaxConcurrency() int {
	if t.Detached() {
		return MaxDetachedRunConcurrency
	}
	return MaxRunConcurrency
}

// EmptyInput says the task was given no input.
func (t TaskSpec) EmptyInput() bool { return len(t.Input) == 0 || string(t.Input) == "{}" }

// ApprovalNames are what an approval program list is matched against
// (ADR-081 §2): the task name, and every program a command line starts, also
// behind sudo, env and the like (ADR-066).
func (t TaskSpec) ApprovalNames() []string {
	names, _ := t.approvalPrograms()
	return append([]string{t.Name}, names...)
}

func (t TaskSpec) approvalPrograms() (names []string, hidden bool) {
	return programsOf(t.Argv())
}

// NeedsApproval reports whether the task on targets hosts waits for a second
// person (ADR-066, ADR-081 §2).
func (t TaskSpec) NeedsApproval(policy domain.RunApprovalPolicy, targets int) bool {
	return len(t.ApprovalReasons(policy, targets)) > 0
}

// ApprovalReasons are the rules that make the task on targets hosts wait for a
// second person, none when it may start at once. It is the one place that
// decides this, for a run that is sent and for one that is only previewed.
func (t TaskSpec) ApprovalReasons(policy domain.RunApprovalPolicy, targets int) []ApprovalReason {
	var reasons []ApprovalReason
	definition, err := t.Definition()
	// No setting turns approval off for an elevation task.
	if err == nil && definition.Elevation {
		reasons = append(reasons, ApprovalReason{Code: ApprovalForRoot})
	}
	if listed := policy.Listed(t.ApprovalNames()); listed != "" {
		reasons = append(reasons, ApprovalReason{Code: ApprovalForProgram, Program: listed})
	} else if _, hidden := t.approvalPrograms(); hidden && len(policy.Programs) > 0 {
		// With a program list, a command whose program cannot be told waits.
		reasons = append(reasons, ApprovalReason{Code: ApprovalForHiddenProgram})
	}
	if policy.TooMany(targets, err == nil && definition.ReadOnly) {
		reasons = append(reasons, ApprovalReason{Code: ApprovalForHosts, MoreThan: policy.MinTargets})
	}
	return reasons
}

// CheckPolicy applies the execution setting and allow list to the tasks they
// cover.
func (t TaskSpec) CheckPolicy(policy domain.ExecutionPolicy) error {
	definition, err := t.Definition()
	if err != nil || !definition.ExecutionPolicy {
		return err
	}
	return policy.Check(t.Argv())
}

// Redacted is the task without what only callers allowed to execute may see:
// a command keeps whether it is detached, any other task keeps no input.
func (t TaskSpec) Redacted() TaskSpec {
	redacted := t
	redacted.Input = nil
	if input, ok := t.Command(); ok {
		redacted.Input = ExecTask(nil, input.Detach, 0).Input
	}
	return redacted
}

// Normalized fills the defaults and, for a command, checks the input and
// re-encodes it, so what is checked is what runs. It does not change t.
func (t TaskSpec) Normalized() (TaskSpec, error) {
	definition, err := t.Definition()
	if err != nil {
		return t, err
	}
	out := t
	out.Input = append(json.RawMessage(nil), t.Input...)
	if out.TimeoutSeconds == 0 && applies(t, configv1.TypePackage) {
		out.TimeoutSeconds = PackageApplyTimeoutSeconds
	}
	if out.TimeoutSeconds == 0 && applies(t, configv1.TypeService) {
		out.TimeoutSeconds = ServiceApplyTimeoutSeconds
	}
	if out.TimeoutSeconds == 0 {
		out.TimeoutSeconds = definition.DefaultTimeoutSeconds
	}
	switch {
	case definition.Command:
		input, err := decodeExecInput(out.Input)
		if err != nil {
			return t, err
		}
		out.Input = ExecTask(input.Argv, input.Detach, 0).Input
	case definition.Elevation:
		input, err := decodePrepareInput(out.Input)
		if err != nil {
			return t, err
		}
		if out.Input, err = json.Marshal(input); err != nil {
			return t, fmt.Errorf("encode %s input: %w", t.Name, err)
		}
	case definition.ConfigItems:
		// The encoding both transports send, so the size checked is the size
		// sent. An input that is not JSON is left for validation to refuse.
		if encoded, err := json.Marshal(out.Input); err == nil && len(out.Input) > 0 {
			out.Input = encoded
		}
	case len(out.Input) == 0:
		out.Input = json.RawMessage(`{}`)
	}
	return out, nil
}

func decodeExecInput(raw json.RawMessage) (ExecRunInput, error) {
	var input ExecRunInput
	invalid := fmt.Errorf("%w: %s input must be an object with argv and, optionally, detach", ErrInvalidResource, TaskExecRun)
	if len(raw) > maxExecInputBytes {
		return input, fmt.Errorf("%w: operation arguments exceed %d bytes", ErrInvalidResource, MaxOperationArgvBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return ExecRunInput{}, invalid
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return ExecRunInput{}, invalid
	}
	return input, nil
}

// applies says t is a config.apply with an item of itemType. An input that
// does not decode is left for validation to refuse.
func applies(t TaskSpec, itemType string) bool {
	if t.Name != agentv1.TaskConfigApply {
		return false
	}
	input, err := configv1.DecodeTaskInput(t.Input, true)
	return err == nil && slices.ContainsFunc(input.Items, func(item configv1.TaskItem) bool { return item.Type == itemType })
}

// validateConfigInput refuses what the executor would refuse as a whole, and
// an input neither transport can carry. The error names no content.
func validateConfigInput(name string, input json.RawMessage) error {
	if len(input) > agentv1.MaxOperationInput {
		return fmt.Errorf("%w: %s input exceeds %d bytes", ErrInvalidResource, name, agentv1.MaxOperationInput)
	}
	if _, err := configv1.DecodeTaskInput(input, name == agentv1.TaskConfigApply); err != nil {
		return fmt.Errorf("%w: invalid %s input", ErrInvalidResource, name)
	}
	return nil
}

// validate checks the task and the scheduling options of an Operation.
func (t TaskSpec) validate(concurrency int, retry *RetrySpec) error {
	definition, err := t.Definition()
	if err != nil {
		return err
	}
	maxTimeout, detached := definition.MaxTimeoutSeconds, false
	switch {
	case definition.Command:
		input, err := decodeExecInput(t.Input)
		if err != nil {
			return err
		}
		if err := domain.ValidateArgv(input.Argv); err != nil {
			return err
		}
		if len(strings.Join(input.Argv, "\x00")) > MaxOperationArgvBytes {
			return fmt.Errorf("%w: operation arguments exceed %d bytes", ErrInvalidResource, MaxOperationArgvBytes)
		}
		if detached = input.Detach; detached {
			maxTimeout = definition.MaxDetachedTimeoutSeconds
		}
	case definition.Elevation:
		// A run of another version stays readable; the dispatcher refuses it.
		if _, err := decodePrepareInput(t.Input); err != nil && !errors.Is(err, ErrPrepareOutdated) {
			return err
		}
	case definition.ConfigItems:
		if err := validateConfigInput(t.Name, t.Input); err != nil {
			return err
		}
	case len(t.Input) > MaxTaskInputBytes || !json.Valid(t.Input) || (len(t.Input) > 0 && t.Input[0] != '{'):
		return fmt.Errorf("%w: task input must be a JSON object of at most %d bytes", ErrInvalidResource, MaxTaskInputBytes)
	}
	if t.TimeoutSeconds < 1 || t.TimeoutSeconds > maxTimeout {
		return fmt.Errorf("%w: %s timeout must be 1..%d seconds", ErrInvalidResource, t.Name, maxTimeout)
	}
	switch {
	case definition.Concurrency && (concurrency < 1 || concurrency > t.MaxConcurrency()):
		return fmt.Errorf("%w: %s concurrency must be 1..%d", ErrInvalidResource, t.Name, t.MaxConcurrency())
	case !definition.Concurrency && concurrency != 0:
		return fmt.Errorf("%w: %s takes no concurrency", ErrInvalidResource, t.Name)
	}
	if retry == nil {
		return nil
	}
	if !definition.Retry {
		return fmt.Errorf("%w: %s cannot be retried", ErrInvalidResource, t.Name)
	}
	if detached {
		return fmt.Errorf("%w: retry applies to attached runs only, not detached ones", ErrInvalidResource)
	}
	if retry.MaxAttempts < MinRetryAttempts || retry.MaxAttempts > MaxRetryAttempts || retry.BackoffSeconds < minRetryBackoffSecs || retry.BackoffSeconds > MaxRetryBackoffSecs {
		return fmt.Errorf("%w: retry needs maxAttempts %d..%d and backoffSeconds %d..%d", ErrInvalidResource,
			MinRetryAttempts, MaxRetryAttempts, minRetryBackoffSecs, MaxRetryBackoffSecs)
	}
	return nil
}
