package api

import (
	"bytes"
	"encoding/json"
)

// TaskExecRun is the task that runs a program over SSH; every other task name
// is an agent capability (ADR-081).
const TaskExecRun = "exec.run"

// TaskSpec is what a run does on every host.
type TaskSpec struct {
	Name           string          `json:"name" yaml:"name"`
	Input          json.RawMessage `json:"input,omitempty" yaml:"input,omitempty"`
	TimeoutSeconds int             `json:"timeoutSeconds" yaml:"timeoutSeconds"`
}

// MarshalYAML writes the input as YAML values rather than bytes.
func (t TaskSpec) MarshalYAML() (any, error) {
	var input any
	if len(t.Input) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(t.Input))
		decoder.UseNumber()
		if err := decoder.Decode(&input); err != nil {
			return nil, err
		}
	}
	return struct {
		Name           string `yaml:"name"`
		Input          any    `yaml:"input,omitempty"`
		TimeoutSeconds int    `yaml:"timeoutSeconds"`
	}{t.Name, plainNumbers(input), t.TimeoutSeconds}, nil
}

// plainNumbers turns json.Number into numbers, which YAML would else quote.
func plainNumbers(value any) any {
	switch v := value.(type) {
	case json.Number:
		if n, err := v.Int64(); err == nil {
			return n
		}
		if f, err := v.Float64(); err == nil {
			return f
		}
		return v.String()
	case map[string]any:
		for key, item := range v {
			v[key] = plainNumbers(item)
		}
	case []any:
		for i, item := range v {
			v[i] = plainNumbers(item)
		}
	}
	return value
}

// Work is the task and how its hosts are scheduled, as the API carries it.
type Work struct {
	Task        TaskSpec   `json:"task" yaml:"task"`
	Concurrency int        `json:"concurrency,omitempty" yaml:"concurrency,omitempty"`
	Retry       *RetrySpec `json:"retry,omitempty" yaml:"retry,omitempty"`
}

// RunSpec is a program to run: the client's view of an exec.run Work.
type RunSpec struct {
	Argv           []string
	TimeoutSeconds int
	Concurrency    int
	// Detach runs the command under a supervisor on each host; the SSH
	// session ends after the launch (timeouts up to 24 h).
	Detach bool
	// Retry says the program is safe to run again (ADR-072).
	Retry *RetrySpec
}

type execRunInput struct {
	Argv   []string `json:"argv,omitempty"`
	Detach bool     `json:"detach,omitempty"`
}

// ProgramWork is the Work that runs a program.
func ProgramWork(run RunSpec) Work {
	input, err := json.Marshal(execRunInput{Argv: run.Argv, Detach: run.Detach})
	if err != nil {
		input = nil // unreachable for strings and a bool; the server refuses it
	}
	return Work{Task: TaskSpec{Name: TaskExecRun, Input: input, TimeoutSeconds: run.TimeoutSeconds},
		Concurrency: run.Concurrency, Retry: run.Retry}
}

// WorkOf is the Work of a program or, when run is nil, of a capability.
func WorkOf(run *RunSpec, capability *TaskSpec) Work {
	if run != nil {
		return ProgramWork(*run)
	}
	if capability != nil {
		return Work{Task: *capability}
	}
	return Work{}
}

// Program returns the program the Work runs, nil for any other task. Argv is
// empty when the server hid it.
func (w Work) Program() *RunSpec {
	if w.Task.Name != TaskExecRun {
		return nil
	}
	var input execRunInput
	// An input that does not decode shows as a hidden command.
	if len(w.Task.Input) > 0 && json.Unmarshal(w.Task.Input, &input) != nil {
		input = execRunInput{}
	}
	return &RunSpec{Argv: input.Argv, Detach: input.Detach, TimeoutSeconds: w.Task.TimeoutSeconds,
		Concurrency: w.Concurrency, Retry: w.Retry}
}

// Capability returns the capability the Work calls, nil for a program.
func (w Work) Capability() *TaskSpec {
	if w.Task.Name == "" || w.Task.Name == TaskExecRun {
		return nil
	}
	task := w.Task
	return &task
}
