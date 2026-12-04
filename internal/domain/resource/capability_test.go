package resource

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
)

func TestCapabilityOperationValidation(t *testing.T) {
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	targets := []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "agent-1"}}
	build := func(task TaskSpec) (*Operation, error) {
		return NewOperation(1, ActorRef{UserID: 1}, OperationSpec{Targets: targets, Task: task}, time.Now())
	}

	op, err := build(TaskSpec{Name: "service.status"})
	if err != nil {
		t.Fatal(err)
	}
	if string(op.Spec.Task.Input) != "{}" || op.Spec.Task.TimeoutSeconds != DefaultTaskTimeoutSeconds || op.Status.Targets[0].State != TargetPending {
		t.Fatalf("capability Operation = %+v", op)
	}

	for _, name := range []string{"service.status", "file_stat", "a", "pkg.v2.list"} {
		if _, err := build(TaskSpec{Name: name, TimeoutSeconds: 1}); err != nil {
			t.Errorf("name %q refused: %v", name, err)
		}
	}
	bad := map[string]TaskSpec{
		"no task":           {},
		"upper case":        {Name: "Service.Status"},
		"leading dot":       {Name: ".status"},
		"double dot":        {Name: "service..status"},
		"space":             {Name: "service status"},
		"too long":          {Name: strings.Repeat("a", maxTaskNameLength+1)},
		"unknown exec task": {Name: "exec.shell"},
		"config task":       {Name: "config.apply"},
		"array input":       {Name: "service.status", Input: json.RawMessage(`[1]`)},
		"invalid input":     {Name: "service.status", Input: json.RawMessage(`{bad`)},
		"oversized input":   {Name: "service.status", Input: json.RawMessage(`{"x":"` + strings.Repeat("a", MaxTaskInputBytes) + `"}`)},
		"negative timeout":  {Name: "service.status", TimeoutSeconds: -1},
		"timeout above max": {Name: "service.status", TimeoutSeconds: MaxTaskTimeoutSeconds + 1},
	}
	for name, task := range bad {
		if _, err := build(task); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: err = %v, want ErrInvalidResource", name, err)
		}
	}
	for name, spec := range map[string]OperationSpec{
		"concurrency": {Concurrency: 1},
		"retry":       {Retry: &RetrySpec{MaxAttempts: 2, BackoffSeconds: 1}},
	} {
		spec.Targets, spec.Task = targets, TaskSpec{Name: "service.status"}
		if _, err := NewOperation(1, ActorRef{UserID: 1}, spec, time.Now()); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("capability with %s: err = %v", name, err)
		}
	}
}

func TestAgentAccessProfileTakesNoSSHSettings(t *testing.T) {
	now := time.Now()
	if _, _, err := NewAccessProfile(1, "agents", "", AccessProfileSpec{Connector: ConnectorAgent, Enabled: true}, 1, now); err != nil {
		t.Fatalf("plain agent profile: %v", err)
	}
	for name, spec := range map[string]AccessProfileSpec{
		"username":       {Username: "root"},
		"authentication": {Authentication: AuthenticationPassword},
		"credential":     {Credential: SecretReference{ID: "s", Version: 1}},
		"host keys":      {HostKeyPolicy: "x"},
		"CAs":            {HostCertificateAuthorities: []string{"ssh-ed25519 AAAA"}},
		"execution":      {Execution: &ExecutionSettings{}},
	} {
		spec.Connector, spec.Enabled = ConnectorAgent, true
		if _, _, err := NewAccessProfile(1, "agents", "", spec, 1, now); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("agent profile with %s: err = %v", name, err)
		}
	}
	if _, _, err := NewAccessProfile(1, "x", "", AccessProfileSpec{Connector: "telnet", Enabled: true}, 1, now); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("unknown connector: err = %v", err)
	}
}
