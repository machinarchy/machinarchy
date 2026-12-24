package resource

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/machinarchy/machinarchy/internal/domain"
)

func TestTaskTableEntries(t *testing.T) {
	for _, name := range []string{TaskExecRun, "system.facts", "runtime.info", "service.status", "system.packages", "service.control", "executor.probe", "config.observe", "config.apply", "future.thing"} {
		d, err := (TaskSpec{Name: name}).Definition()
		if err != nil || len(d.Connectors) == 0 || d.MaxTimeoutSeconds <= 0 {
			t.Errorf("%s: %+v, %v", name, d, err)
		}
		// Only the program run over SSH is under the execution policy.
		if isRun := name == TaskExecRun; d.Command != isRun || d.ExecutionPolicy != isRun || d.Concurrency != isRun || d.Retry != isRun {
			t.Errorf("%s: %+v", name, d)
		}
	}
}

// Privilege is a property of the task name, never of its input, and only the
// controller's own table grants it (ADR-075 §4).
func TestPrivilegedTasks(t *testing.T) {
	for name, want := range map[string]bool{
		TaskExecRun: false, "system.facts": false, "service.control": false, "future.thing": false, "executor.probe": true, "config.observe": true, "config.apply": true,
	} {
		task := TaskSpec{Name: name, Input: json.RawMessage(`{"privileged":true}`)}
		if task.Privileged() != want {
			t.Errorf("%s: privileged = %v", name, !want)
		}
	}
	probe, err := (TaskSpec{Name: "executor.probe"}).Definition()
	if err != nil || probe.ReadOnly || probe.Command || probe.Retry || probe.Concurrency {
		t.Fatalf("executor.probe: %+v, %v", probe, err)
	}
	for _, name := range []string{"executor.upgrade", "executor.anything"} {
		if _, err := (TaskSpec{Name: name}).Definition(); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestExecTaskInput(t *testing.T) {
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	build := func(input string) (*Operation, error) {
		return NewOperation(1, ActorRef{UserID: 1}, OperationSpec{Concurrency: 1,
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}},
			Task:    TaskSpec{Name: TaskExecRun, Input: json.RawMessage(input), TimeoutSeconds: 10}}, time.Now())
	}
	// What is stored, checked and run is the canonical form.
	op, err := build(`{ "argv": ["rm"], "ARGV": ["uptime"] }`)
	if err != nil || string(op.Spec.Task.Input) != `{"argv":["uptime"]}` || op.Spec.Task.Argv()[0] != "uptime" {
		t.Fatalf("canonical input = %v, %v", op, err)
	}
	for name, input := range map[string]string{
		"none":           ``,
		"no argv":        `{}`,
		"unknown member": `{"argv":["uptime"],"shell":true}`,
		"two values":     `{"argv":["uptime"]}{}`,
		"not an object":  `["uptime"]`,
		"control byte":   `{"argv":["echo","a\u0000b"]}`,
		"too long":       `{"argv":["echo","` + strings.Repeat("a", MaxOperationArgvBytes) + `"]}`,
	} {
		if _, err := build(input); !errors.Is(err, ErrInvalidResource) && !errors.Is(err, domain.ErrInvalidInput) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestTaskApprovalAndPolicy(t *testing.T) {
	run := func(argv ...string) TaskSpec { return ExecTask(argv, false, 30) }
	named := func(name string) TaskSpec { return TaskSpec{Name: name} }
	byCount := domain.RunApprovalPolicy{MinTargets: 2}
	list := func(entries ...string) domain.RunApprovalPolicy { return domain.RunApprovalPolicy{Programs: entries} }
	for _, tc := range []struct {
		policy  domain.RunApprovalPolicy
		task    TaskSpec
		targets int
		want    bool
	}{
		{domain.RunApprovalPolicy{}, run("rm", "-rf", "/"), 200, false},
		{byCount, run("uptime"), 3, true},
		{byCount, run("uptime"), 2, false},
		{list("systemctl"), run("systemctl", "stop", "x"), 1, true},
		{list("reboot"), run("/usr/sbin/reboot"), 1, true},
		{list("rm"), run("rmdir", "x"), 1, false},
		{list("exec.run"), run("uptime"), 1, true},
		{domain.RunApprovalPolicy{}, named("service.control"), 100, false},
		{byCount, named("service.control"), 3, true},
		{byCount, named("service.control"), 2, false},
		{byCount, named("future.thing"), 3, true},
		{byCount, named("runtime.info"), 100, false},
		{byCount, named("system.facts"), 100, false},
		{byCount, named("system.packages"), 100, false},
		{byCount, named("service.status"), 100, false},
		{list("service.status"), named("service.status"), 1, true},
		{list("control"), named("service.control"), 100, false}, // exact name only
	} {
		if got := tc.task.NeedsApproval(tc.policy, tc.targets); got != tc.want {
			t.Errorf("%+v %s %s on %d = %v, want %v", tc.policy, tc.task.Name, tc.task.Input, tc.targets, got, tc.want)
		}
	}

	var nothing domain.ExecutionPolicy
	if err := run("uptime").CheckPolicy(nothing); !errors.Is(err, domain.ErrExecutionNotAllowed) {
		t.Errorf("a program with execution disabled: %v", err)
	}
	if err := named("service.control").CheckPolicy(nothing); err != nil {
		t.Errorf("a capability with execution disabled: %v", err)
	}
	if err := named("exec.shell").CheckPolicy(nothing); !errors.Is(err, ErrInvalidResource) {
		t.Errorf("a reserved name: %v", err)
	}
}

func TestTaskRedaction(t *testing.T) {
	run := ExecTask([]string{"mysql", "-pS3cret"}, true, 30).Redacted()
	if string(run.Input) != `{"detach":true}` || !run.Detached() || run.Argv() != nil || run.TimeoutSeconds != 30 {
		t.Errorf("redacted run = %+v %s", run, run.Input)
	}
	other := TaskSpec{Name: "service.control", Input: json.RawMessage(`{"token":"s"}`), TimeoutSeconds: 5}.Redacted()
	if other.Input != nil || other.Name != "service.control" {
		t.Errorf("redacted capability = %+v", other)
	}
}

// executor.prepare is held for approval whatever the settings say, takes only
// task names for the root-owned allow list and has no scheduling options.
func TestExecutorPrepareTask(t *testing.T) {
	profile, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	task := func(input string) TaskSpec {
		return TaskSpec{Name: TaskExecutorPrepare, Input: json.RawMessage(strings.ReplaceAll(input, "P", string(profile))), TimeoutSeconds: 60}
	}
	d, err := task(`{}`).Definition()
	if err != nil || !d.Elevation || d.Privileged || d.ReadOnly || d.Retry || d.Concurrency || d.ExecutionPolicy {
		t.Fatalf("%+v, %v", d, err)
	}
	if !task(`{}`).NeedsApproval(domain.RunApprovalPolicy{}, 1) {
		t.Fatal("not held for approval")
	}
	got, err := task(`{"profile":"P","allow":["system.facts","executor.probe","system.facts"]}`).Normalized()
	if want := `{"profile":"` + string(profile) + `","allow":["executor.probe","system.facts"]}`; err != nil || string(got.Input) != want {
		t.Fatalf("%s, %v", got.Input, err)
	}
	if err := got.validate(0, nil); err != nil {
		t.Fatal(err)
	}
	if err := got.validate(0, &RetrySpec{MaxAttempts: 2, BackoffSeconds: 5}); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("retry: %v", err)
	}
	for name, input := range map[string]string{
		"no profile":        `{"allow":[]}`,
		"bad profile":       `{"profile":"../x","allow":[]}`,
		"no allow list":     `{"profile":"P"}`,
		"null allow list":   `{"profile":"P","allow":null}`,
		"remove with allow": `{"profile":"P","allow":["executor.probe"],"remove":true}`,
		"new line":          `{"profile":"P","allow":["a\nexec.run"]}`,
		"comment":           `{"profile":"P","allow":["# x"]}`,
		"shell":             `{"profile":"P","allow":["$(id)"]}`,
		"itself":            `{"profile":"P","allow":["executor.prepare"]}`,
		"unknown member":    `{"profile":"P","allow":[],"sudo":"x"}`,
		"trailing":          `{"profile":"P","allow":[]}{}`,
	} {
		if _, err := task(input).Normalized(); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := task(`{"profile":"P","remove":true}`).Normalized(); err != nil {
		t.Fatalf("remove: %v", err)
	}
}

// A Host allows a configuration task per item, so its bare name allows nothing:
// a new submission is refused and says what to do. An input stored before that
// rule stays readable, so a run that waits or was approved is not lost.
func TestExecutorPrepareRefusesConfigurationTasks(t *testing.T) {
	profile, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"config.observe", "config.apply", "config.apply file /etc/myapp/", "config.observe service nginx.service"} {
		input, err := json.Marshal(PrepareInput{Profile: profile, Allow: []string{"executor.probe", name}})
		if err != nil {
			t.Fatal(err)
		}
		_, err = TaskSpec{Name: TaskExecutorPrepare, Input: input}.Normalized()
		if !errors.Is(err, ErrInvalidResource) || !strings.Contains(err.Error(), "assignments allow-list") {
			t.Errorf("%s: %v", name, err)
		}
	}
	stored := TaskSpec{Name: TaskExecutorPrepare, TimeoutSeconds: 300,
		Input: json.RawMessage(`{"profile":"` + string(profile) + `","allow":["config.apply","executor.probe"]}`)}
	if err := stored.validate(0, nil); err != nil {
		t.Errorf("stored: %v", err)
	}
	if input, err := stored.PrepareInput(); err != nil || len(input.Allow) != 2 {
		t.Errorf("stored input: %+v, %v", input, err)
	}
}

// Configuration tasks are the controller's own, take a configv1.TaskInput and
// are bounded by what both transports carry (ADR-078 §2).
func TestConfigurationTasks(t *testing.T) {
	for name, readOnly := range map[string]bool{"config.observe": true, "config.apply": false} {
		d, err := (TaskSpec{Name: name}).Definition()
		if err != nil || !d.Internal || !d.Privileged || !d.ConfigItems || d.ReadOnly != readOnly || d.Retry || d.Command {
			t.Fatalf("%s: %+v, %v", name, d, err)
		}
	}
	if _, err := (TaskSpec{Name: "config.other"}).Definition(); !errors.Is(err, ErrInvalidResource) {
		t.Fatalf("config.other: %v", err)
	}
	hostID, err := NewResourceID()
	if err != nil {
		t.Fatal(err)
	}
	build := func(name, input string) (*Operation, error) {
		return NewOperation(1, ActorRef{UserID: 1}, OperationSpec{
			Targets: []OperationTargetSpec{{HostID: hostID, HostGeneration: 1, DisplayName: "web-1"}},
			Task:    TaskSpec{Name: name, Input: json.RawMessage(input)}}, time.Now())
	}
	key := `"fingerprintKey":"` + strings.Repeat("A", 43) + `="`
	item := func(id, extra, content string) string {
		return `{"id":"` + id + `","type":"file","spec":{"path":"/etc/` + id + `","content":"` + content + `"}` + extra + `}`
	}
	input := func(items ...string) string { return `{` + key + `,"items":[` + strings.Join(items, ",") + `]}` }
	fingerprint := `,"fingerprint":"sha256:` + strings.Repeat("a", 64) + `"`
	if _, err := build("config.observe", input(item("a", "", "x"))); err != nil {
		t.Fatalf("observe: %v", err)
	}
	if _, err := build("config.apply", input(item("a", fingerprint, "x"))); err != nil {
		t.Fatalf("apply: %v", err)
	}
	large := strings.Repeat("a", 30<<10)
	for label, tc := range map[string][2]string{
		"no input":                  {"config.observe", ``},
		"empty object":              {"config.observe", `{}`},
		"not JSON":                  {"config.observe", `{`},
		"observe with fingerprint":  {"config.observe", input(item("a", fingerprint, "x"))},
		"apply without fingerprint": {"config.apply", input(item("a", "", "x"))},
		"over the transport bound":  {"config.observe", input(item("a", "", large), item("b", "", large), item("c", "", large))},
		// Each < is sent as six bytes, which the bound counts.
		"over the bound once encoded": {"config.observe", input(item("a", "", strings.Repeat("<", 12<<10)))},
	} {
		if _, err := build(tc[0], tc[1]); !errors.Is(err, ErrInvalidResource) {
			t.Errorf("%s: %v", label, err)
		}
	}
}
